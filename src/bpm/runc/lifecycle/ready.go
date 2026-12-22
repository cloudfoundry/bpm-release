// Copyright (C) 2026-Present CloudFoundry.org Foundation, Inc. All rights reserved.
//
// This program and the accompanying materials are made available under
// the terms of the under the Apache License, Version 2.0 (the "License”);
// you may not use this file except in compliance with the License.
//
// You may obtain a copy of the License at
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS, WITHOUT
// WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.  See the
// License for the specific language governing permissions and limitations
// under the License.

package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"code.cloudfoundry.org/lager/v3"
	"github.com/opencontainers/runtime-spec/specs-go"

	"bpm/config"
)

const (
	ReadyPollInterval        = 250 * time.Millisecond
	ReadyCheckInterval       = 1 * time.Second
	MaxReadyCheckOutputBytes = 64 * 1024

	readyCheckOutputTruncation = "\n... output truncated ..."
)

var errNotRunning = errors.New("container is not running")

// WaitReady blocks until the process's container is running and, if the
// process has a ready_check, until the check passes. The check runs inside the
// container once per ReadyCheckInterval. It fails if the container stops or
// disappears, and when ctx is cancelled, reporting the last output of the check.
func (j *RuncLifecycle) WaitReady(ctx context.Context, logger lager.Logger, cfg *config.BPMConfig, procCfg *config.ProcessConfig) error {
	logger = logger.Session("wait-ready")

	for {
		running, initPid, err := j.containerRunning(cfg)
		if err != nil {
			return err
		}
		if running {
			if err := ensurePidFile(logger, cfg.PidFile().External(), initPid); err != nil {
				return err
			}
			break
		}
		if err := j.sleep(ctx, ReadyPollInterval); err != nil {
			return fmt.Errorf("interrupted while waiting for the container to run: %w", err)
		}
	}
	logger.Info("container-running")

	if procCfg.ReadyCheck == nil {
		return nil
	}

	var lastOutput string
	for attempt := 1; ; attempt++ {
		out := &limitedBuffer{limit: MaxReadyCheckOutputBytes}
		logger.Info("running-ready-check", lager.Data{"attempt": attempt})
		err := j.RunCheck(ctx, logger, cfg, procCfg, procCfg.ReadyCheck.Command(), out, out)
		if err == nil {
			logger.Info("ready-check-passed", lager.Data{"attempt": attempt})
			return nil
		}

		lastOutput = out.String()
		if out.truncated {
			lastOutput += readyCheckOutputTruncation
		}
		if ctx.Err() != nil {
			return interrupted(ctx.Err(), lastOutput)
		}
		logger.Info("ready-check-failed", lager.Data{"attempt": attempt, "error": err.Error(), "output": lastOutput})

		if err := j.sleep(ctx, ReadyCheckInterval); err != nil {
			return interrupted(err, lastOutput)
		}
		if running, _, err := j.containerRunning(cfg); err != nil || !running {
			if err == nil {
				err = errNotRunning
			}
			return withOutput(err, lastOutput)
		}
	}
}

// containerRunning reports whether the container is running, and fails if it is
// gone or has stopped. A container that is still being created is not yet running.
// For a running container it also returns the pid of its init.
func (j *RuncLifecycle) containerRunning(cfg *config.BPMConfig) (bool, int, error) {
	state, err := j.runcClient.ContainerState(cfg.ContainerID())
	if err != nil {
		return false, 0, fmt.Errorf("failed to get container state: %w", err)
	}
	if state == nil {
		return false, 0, errNotRunning
	}
	switch state.Status {
	case specs.StateCreating, specs.StateCreated:
		return false, 0, nil
	case specs.StateRunning:
		return true, state.Pid, nil
	default:
		return false, 0, fmt.Errorf("%w: state is %s", errNotRunning, state.Status)
	}
}

// ensurePidFile makes the pid file name initPid. Its only reader is the
// supervisor (systemd PIDFile=), and runc's state is the source of truth, so a
// missing or different pid is replaced rather than reported.
func ensurePidFile(logger lager.Logger, path string, initPid int) error {
	want := strconv.Itoa(initPid)
	if contents, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(contents)) == want {
		return nil
	}

	logger.Info("rewriting-pidfile", lager.Data{"path": path, "pid": initPid})
	if err := writeFileAtomic(path, []byte(want)); err != nil {
		return fmt.Errorf("failed to write pid file %s: %w", path, err)
	}
	return nil
}

// writeFileAtomic replaces path with a 0644 file so that a reader never sees a
// partial pid.
func writeFileAtomic(path string, contents []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck

	_, err = tmp.Write(contents)
	if err == nil {
		err = tmp.Chmod(0644)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (j *RuncLifecycle) sleep(ctx context.Context, d time.Duration) error {
	timer := j.clock.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C():
		return nil
	}
}

func interrupted(err error, lastOutput string) error {
	return withOutput(fmt.Errorf("interrupted while waiting for ready_check: %w", err), lastOutput)
}

func withOutput(err error, lastOutput string) error {
	if lastOutput == "" {
		return err
	}
	return fmt.Errorf("%w; last ready_check output: %s", err, lastOutput)
}

// limitedBuffer keeps at most limit bytes and silently drops the rest.
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := b.limit - b.buf.Len(); n > remaining {
		b.truncated = true
		p = p[:remaining]
	}
	b.buf.Write(p)
	return n, nil
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}
