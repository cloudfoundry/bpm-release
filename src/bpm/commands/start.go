// Copyright (C) 2017-Present CloudFoundry.org Foundation, Inc. All rights reserved.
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
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"bpm/config"
	"bpm/exitstatus"
	"bpm/models"
	"bpm/runc/lifecycle"
)

var waitReady bool

func init() {
	startCommand.Flags().BoolVar(&waitReady, "wait-ready", false, "wait until the process is ready before returning")
	startCommand.Flags().StringVarP(&procName, "process", "p", "", "optional process name")
	RootCmd.AddCommand(startCommand)
}

var startCommand = &cobra.Command{
	RunE:     start,
	Short:    "starts a BOSH Process",
	Use:      "start <job-name>",
	PreRunE:  startPre,
	PostRunE: startPost,
}

func startPre(cmd *cobra.Command, args []string) error {
	if err := validateInput(args); err != nil {
		return err
	}

	cmd.SilenceUsage = true

	if err := setupBpmLogs("start"); err != nil {
		return err
	}

	return acquireLifecycleLock()
}

func startPost(cmd *cobra.Command, args []string) error {
	if waitReady {
		return nil // start has already released the lock
	}
	return releaseLifecycleLock()
}

func start(cmd *cobra.Command, _ []string) error {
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
		if waitReady {
			return releaseLockAndWaitReady(runcLifecycle, procCfg)
		}
		return nil
	case models.ProcessStateFailed:
		logger.Info("removing-stopped-process")
		if err := runcLifecycle.RemoveProcess(logger, bpmCfg); err != nil {
			logger.Error("failed-to-cleanup", err)
			return fmt.Errorf("failed to clean up stale job-process: %s", err)
		}
		fallthrough
	default:
		if err := runcLifecycle.StartProcess(logger, bpmCfg, procCfg); err != nil {
			logger.Error("failed-to-start", err)
			return fmt.Errorf("failed to start job-process: %s", err)
		}
	}

	if waitReady {
		return releaseLockAndWaitReady(runcLifecycle, procCfg)
	}
	return nil
}

// releaseLockAndWaitReady releases the lifecycle lock first so that bpm stop
// is not blocked for as long as the process takes to become ready.
func releaseLockAndWaitReady(runcLifecycle *lifecycle.RuncLifecycle, procCfg *config.ProcessConfig) error {
	if err := releaseLifecycleLock(); err != nil {
		return err
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	received := make(chan syscall.Signal, 1)
	go func() {
		select {
		case sig := <-signals:
			received <- sig.(syscall.Signal)
			cancel()
		case <-ctx.Done():
		}
	}()

	if err := runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg); err != nil {
		logger.Error("failed-waiting-for-ready", err)
		select {
		case sig := <-received:
			// Exit the way a service exits on the signal it was told to stop
			// with, so that a supervisor stopping the unit counts it as clean.
			return exitstatus.ForSignal(sig, err)
		default:
			return err
		}
	}
	return nil
}
