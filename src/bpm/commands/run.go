// Copyright (C) 2018-Present CloudFoundry.org Foundation, Inc. All rights reserved.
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

package commands

import (
	"bytes"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"code.cloudfoundry.org/lager/v3"
	"github.com/spf13/cobra"

	"bpm/config"
	"bpm/exitstatus"
	"bpm/models"
	"bpm/runc/lifecycle"
	"bpm/sdnotify"
)

const (
	readyPollInterval          = 250 * time.Millisecond
	readyCheckInterval         = 1 * time.Second
	maxReadyCheckOutputBytes   = 64 * 1024
	readyCheckOutputTruncation = "\n... output truncated ..."
)

var (
	// Volumes which come from command-line flags.
	volumes []string

	// Environment variables which come from command-line flags.
	env []string

	systemdMode bool
)

func init() {
	runCommand.Flags().StringVarP(&procName, "process", "p", "", "the optional process name")
	runCommand.Flags().StringArrayVarP(&volumes, "volume", "v", []string{}, "Optional list of volumes (format: <path>[:<options>])")
	runCommand.Flags().StringArrayVarP(&env, "env", "e", []string{}, "Additional environment variables (format: KEY=VALUE")
	runCommand.Flags().BoolVar(&systemdMode, "systemd", false, "enable systemd readiness and shutdown behavior")
	RootCmd.AddCommand(runCommand)
}

var runCommand = &cobra.Command{
	RunE:     run,
	Short:    "runs a bosh process synchronously",
	Use:      "run <job-name>",
	PreRunE:  runPre,
	PostRunE: runPost,
}

func runPre(cmd *cobra.Command, args []string) error {
	if err := validateInput(args); err != nil {
		return err
	}

	cmd.SilenceUsage = true

	if err := setupBpmLogs("run"); err != nil {
		return err
	}

	if err := acquireLifecycleLock(); err != nil {
		return err
	}
	markRunLifecycleLockHeld(true)
	return nil
}

func runPost(cmd *cobra.Command, args []string) error {
	return releaseRunLifecycleLock()
}

func releaseRunLifecycleLock() error {
	runLockMu.Lock()
	defer runLockMu.Unlock()
	if !runLockHeld {
		return nil
	}
	runLockHeld = false
	return releaseLifecycleLock()
}

func runLifecycleLockHeld() bool {
	runLockMu.Lock()
	defer runLockMu.Unlock()
	return runLockHeld
}

func markRunLifecycleLockHeld(held bool) {
	runLockMu.Lock()
	runLockHeld = held
	runLockMu.Unlock()
}

func run(cmd *cobra.Command, _ []string) error {
	logger.Info("starting")
	defer logger.Info("complete")

	jobCfg, err := bpmCfg.ParseJobConfig()
	if err != nil {
		logger.Error("failed-to-parse-config", err)
		return fmt.Errorf("failed to parse job configuration: %s", err)
	}

	procCfg, err := processByNameFromJobConfig(jobCfg, procName)
	if err != nil {
		logger.Error("process-not-defined", err)
		return fmt.Errorf("process %q not present in job configuration (%s)", procName, bpmCfg.JobConfig())
	}

	if err = procCfg.AddVolumes(volumes, boshEnv, bpmCfg.DefaultVolumes()); err != nil {
		logger.Error("invalid-volume-definition", err)
		return err
	}

	if err = procCfg.AddEnvVars(env, boshEnv, bpmCfg.DefaultVolumes()); err != nil {
		logger.Error("invalid-environment-definition", err)
		return err
	}

	runcLifecycle, err := newRuncLifecycle()
	if err != nil {
		return err
	}
	process, err := runcLifecycle.StatProcess(bpmCfg)
	if err != nil && !lifecycle.IsNotExist(err) {
		logger.Error("failed-getting-job", err)

		if cerr := forceCleanupBrokenRuncState(logger, runcLifecycle); cerr != nil {
			logger.Error("failed-cleaning-up-broken-job", cerr)
			return cerr
		}
	}

	var state string
	if process != nil {
		state = process.Status
	}

	switch state {
	case models.ProcessStateRunning:
		logger.Info("process-already-running")
		return fmt.Errorf("process %q is already running", procName)
	case models.ProcessStateFailed:
		logger.Info("removing-stopped-process")
		if err := runcLifecycle.RemoveProcess(logger, bpmCfg); err != nil {
			logger.Error("failed-to-cleanup", err)
			return fmt.Errorf("failed to clean up stale job-process: %s", err)
		}
		fallthrough
	default:
		return superviseProcess(runcLifecycle, procCfg)
	}
}

type runResult struct {
	status int
	err    error
}

// superviseProcess runs the workload in the foreground and releases the lock
// once runc reports that the container is running.
func superviseProcess(runcLifecycle *lifecycle.RuncLifecycle, procCfg *config.ProcessConfig) error {
	if !systemdMode {
		done := make(chan struct{})
		watcherDone := make(chan struct{})
		go releaseLockWhenRunning(runcLifecycle, done, watcherDone)
		status, err := runcLifecycle.RunProcess(logger, bpmCfg, procCfg)
		close(done)
		<-watcherDone
		if releaseErr := releaseRunLifecycleLock(); releaseErr != nil {
			return releaseErr
		}
		if err != nil {
			return &exitstatus.Error{Status: status, Err: fmt.Errorf("failed to run job-process: %s", err)}
		}
		return nil
	}

	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigs)

	readyTimeout, err := procCfg.ParseReadyTimeout()
	if err != nil {
		return err
	}
	logger.Info("ready-timeout", lager.Data{"ready_timeout": readyTimeout.String(), "ready_check": procCfg.ReadyCheck})

	done := make(chan struct{})
	defer close(done)
	running := make(chan struct{}, 1)
	go notifyWhenReady(runcLifecycle, procCfg, done, running)

	result := make(chan runResult, 1)
	go func() {
		status, err := runcLifecycle.RunProcess(logger, bpmCfg, procCfg)
		result <- runResult{status, err}
	}()

	var r runResult
	requestedStop := false
	containerRunning := false
	for {
		select {
		case <-running:
			containerRunning = true
			if err := releaseRunLifecycleLock(); err != nil {
				return err
			}
		case r = <-result:
			goto finished
		case sig := <-sigs:
			requestedStop = true
			logger.Info("signal-received", lager.Data{"signal": sig.String()})
			if !containerRunning {
				select {
				case <-running:
				case r = <-result:
					requestedStop = false
					goto finished
				}
			}
			if !runLifecycleLockHeld() {
				if err := acquireLifecycleLock(); err != nil {
					return err
				}
				markRunLifecycleLockHeld(true)
			}
			if err := runcLifecycle.StopProcess(logger, bpmCfg, procCfg, DefaultStopTimeout); err != nil {
				// Not stopped within the grace period (StopProcess sent SIGQUIT).
				logger.Error("failed-to-stop-gracefully", err)
			}
			if err := runcLifecycle.RemoveProcess(logger, bpmCfg); err != nil {
				logger.Error("failed-to-cleanup", err)
			}
			if err := releaseRunLifecycleLock(); err != nil {
				logger.Error("failed-to-release-lifecycle-lock", err)
			}
			r = <-result
			goto finished
		}
	}

finished:
	if err := releaseRunLifecycleLock(); err != nil {
		return err
	}

	if systemdMode && requestedStop {
		logger.Info("workload-exit-status", lager.Data{"status": r.status, "requested_stop": true})
		return nil
	}
	if r.err != nil {
		return &exitstatus.Error{
			Status: r.status,
			Err:    fmt.Errorf("failed to run job-process: %s", r.err),
		}
	}
	return nil
}

func releaseLockWhenRunning(runcLifecycle *lifecycle.RuncLifecycle, done <-chan struct{}, finished chan<- struct{}) {
	defer close(finished)
	for {
		process, err := runcLifecycle.StatProcess(bpmCfg)
		if err == nil && process != nil && process.Status == models.ProcessStateRunning {
			if err := releaseRunLifecycleLock(); err != nil {
				logger.Error("failed-to-release-lifecycle-lock", err)
			}
			return
		}
		select {
		case <-done:
			return
		case <-time.After(readyPollInterval):
		}
	}
}

func notifyWhenReady(runcLifecycle *lifecycle.RuncLifecycle, procCfg *config.ProcessConfig, done <-chan struct{}, running chan<- struct{}) {
	l := logger.Session("notify-ready")

	for {
		p, err := runcLifecycle.StatProcess(bpmCfg)
		if err == nil && p.Status == models.ProcessStateRunning {
			running <- struct{}{}
			break
		}
		select {
		case <-done:
			return
		case <-time.After(readyPollInterval):
		}
	}
	l.Info("container-running")

	if procCfg.ReadyCheck != nil {
		sendNotify(l, "STATUS=container running; waiting for ready_check")
		for attempt := 1; ; attempt++ {
			out := newLimitedBuffer(maxReadyCheckOutputBytes)
			err := runcLifecycle.RunCheck(l, bpmCfg, procCfg, procCfg.ReadyCheck.Command(), out, out)
			if err == nil {
				l.Info("ready-check-passed", lager.Data{"attempt": attempt})
				break
			}
			output := out.String()
			if out.Truncated() {
				output += readyCheckOutputTruncation
			}
			l.Info("ready-check-failed", lager.Data{"attempt": attempt, "error": err.Error(), "output": output})
			select {
			case <-done:
				return
			case <-time.After(readyCheckInterval):
			}
		}
	}

	sendNotify(l, "READY=1\nSTATUS=ready")
}

type limitedBuffer struct {
	bytes.Buffer
	limit     int
	truncated bool
}

func newLimitedBuffer(limit int) *limitedBuffer {
	return &limitedBuffer{limit: limit}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.Len()
	if remaining <= 0 {
		b.truncated = b.truncated || len(p) > 0
		return len(p), nil
	}
	if len(p) > remaining {
		b.truncated = true
		b.Buffer.Write(p[:remaining])
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

func (b *limitedBuffer) Truncated() bool {
	return b.truncated
}

func sendNotify(l lager.Logger, state string) {
	if _, err := sdnotify.Notify(state); err != nil {
		l.Error("sd-notify-failed", err, lager.Data{"state": state})
		return
	}
	l.Info("sd-notify", lager.Data{"state": state})
}
