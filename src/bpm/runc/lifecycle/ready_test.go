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

package lifecycle_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"code.cloudfoundry.org/clock/fakeclock"
	"code.cloudfoundry.org/lager/v3/lagertest"
	"github.com/onsi/gomega/gbytes"
	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/mock/gomock"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"bpm/bosh"
	"bpm/config"
	"bpm/runc/lifecycle"
	"bpm/runc/lifecycle/mock_lifecycle"
)

var _ = Describe("WaitReady", func() {
	var (
		mockCtrl       *gomock.Controller
		fakeRuncClient *mock_lifecycle.MockRuncClient
		fakeClock      *fakeclock.FakeClock
		logger         *lagertest.TestLogger

		bpmCfg  *config.BPMConfig
		procCfg *config.ProcessConfig

		runcLifecycle *lifecycle.RuncLifecycle
		ctx           context.Context
		cancel        context.CancelFunc
		result        chan error
	)

	const initPid = 4242
	running := &specs.State{Status: specs.StateRunning, Pid: initPid}

	BeforeEach(func() {
		mockCtrl = gomock.NewController(GinkgoT())
		fakeRuncClient = mock_lifecycle.NewMockRuncClient(mockCtrl)
		fakeRuncAdapter := mock_lifecycle.NewMockRuncAdapter(mockCtrl)
		fakeUserFinder := mock_lifecycle.NewMockUserFinder(mockCtrl)
		fakeClock = fakeclock.NewFakeClock(time.Now())
		logger = lagertest.NewTestLogger("ready")

		fakeUserFinder.EXPECT().Lookup("vcap").Return(specs.User{Username: "vcap"}, nil).AnyTimes()
		fakeRuncAdapter.EXPECT().BuildSpec(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
			Return(specs.Spec{Process: &specs.Process{}}, nil).AnyTimes()

		boshRoot := GinkgoT().TempDir()
		bpmCfg = config.NewBPMConfig(bosh.NewEnv(boshRoot), "example", "server")
		Expect(os.MkdirAll(bpmCfg.PidDir().External(), 0755)).To(Succeed())
		procCfg = &config.ProcessConfig{
			Executable: "/bin/sleep",
			ReadyCheck: &config.ReadyCheck{Executable: "/bin/check", Args: []string{"--port", "80"}},
		}

		runcLifecycle = lifecycle.NewRuncLifecycle(fakeRuncClient, fakeRuncAdapter, fakeUserFinder, nil, fakeClock, nil)
		ctx, cancel = context.WithCancel(context.Background())
		result = make(chan error, 1)
	})

	AfterEach(func() {
		cancel()
		mockCtrl.Finish()
	})

	waitReady := func() {
		go func() {
			defer GinkgoRecover()
			result <- runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)
		}()
	}

	tick := func(d time.Duration) {
		Eventually(fakeClock.WatcherCount).Should(Equal(1))
		fakeClock.Increment(d)
	}

	failCheck := func(output string) func(context.Context, string, specs.Process, []string, io.Writer, io.Writer) error {
		return func(_ context.Context, _ string, _ specs.Process, _ []string, stdout, _ io.Writer) error {
			_, err := stdout.Write([]byte(output))
			Expect(err).NotTo(HaveOccurred())
			return errors.New("exit status 1")
		}
	}

	It("returns as soon as the container is running when there is no ready_check", func() {
		procCfg.ReadyCheck = nil
		fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(running, nil)

		Expect(runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)).To(Succeed())
	})

	Describe("the pid file", func() {
		pidFile := func() string { return bpmCfg.PidFile().External() }

		BeforeEach(func() {
			procCfg.ReadyCheck = nil
			fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(running, nil)
		})

		It("is created with the container's init pid when it is missing", func() {
			Expect(runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)).To(Succeed())

			Expect(os.ReadFile(pidFile())).To(Equal([]byte("4242")))
			info, err := os.Stat(pidFile())
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode().Perm()).To(Equal(os.FileMode(0644)))
			Expect(logger).To(gbytes.Say("rewriting-pidfile"))
		})

		It("is rewritten when it names another pid", func() {
			Expect(os.WriteFile(pidFile(), []byte("999"), 0644)).To(Succeed())

			Expect(runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)).To(Succeed())

			Expect(os.ReadFile(pidFile())).To(Equal([]byte("4242")))
			Expect(logger).To(gbytes.Say("rewriting-pidfile"))
		})

		It("is rewritten when it is not a pid", func() {
			Expect(os.WriteFile(pidFile(), []byte(""), 0644)).To(Succeed())

			Expect(runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)).To(Succeed())

			Expect(os.ReadFile(pidFile())).To(Equal([]byte("4242")))
		})

		It("is left alone when it already names the init pid", func() {
			Expect(os.WriteFile(pidFile(), []byte("4242\n"), 0600)).To(Succeed())

			Expect(runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)).To(Succeed())

			Expect(os.ReadFile(pidFile())).To(Equal([]byte("4242\n")))
			info, err := os.Stat(pidFile())
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode().Perm()).To(Equal(os.FileMode(0600)))
			Expect(logger).NotTo(gbytes.Say("rewriting-pidfile"))
		})

		It("leaves no temporary files behind", func() {
			Expect(runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)).To(Succeed())

			entries, err := os.ReadDir(filepath.Dir(pidFile()))
			Expect(err).NotTo(HaveOccurred())
			Expect(entries).To(HaveLen(1))
		})

		It("makes WaitReady fail when it cannot be written", func() {
			Expect(os.RemoveAll(bpmCfg.PidDir().External())).To(Succeed())

			Expect(runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)).To(MatchError(ContainSubstring("pid file")))
		})
	})

	It("waits for a container that is still being created before checking readiness", func() {
		procCfg.ReadyCheck = nil
		gomock.InOrder(
			fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(&specs.State{Status: specs.StateCreated}, nil),
			fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(running, nil),
		)

		waitReady()
		Consistently(result, 100*time.Millisecond).ShouldNot(Receive())
		tick(lifecycle.ReadyPollInterval)
		Eventually(result).Should(Receive(BeNil()))
	})

	It("retries the ready_check every second until it passes", func() {
		fakeRuncClient.EXPECT().ContainerState(bpmCfg.ContainerID()).Return(running, nil).AnyTimes()
		command := []string{"/bin/check", "--port", "80"}
		gomock.InOrder(
			fakeRuncClient.EXPECT().ExecCommand(gomock.Any(), bpmCfg.ContainerID(), gomock.Any(), command, gomock.Any(), gomock.Any()).
				DoAndReturn(failCheck("not yet 1")),
			fakeRuncClient.EXPECT().ExecCommand(gomock.Any(), bpmCfg.ContainerID(), gomock.Any(), command, gomock.Any(), gomock.Any()).
				DoAndReturn(failCheck("not yet 2")),
			fakeRuncClient.EXPECT().ExecCommand(gomock.Any(), bpmCfg.ContainerID(), gomock.Any(), command, gomock.Any(), gomock.Any()).
				Return(nil),
		)

		waitReady()
		tick(lifecycle.ReadyCheckInterval)
		Consistently(result, 100*time.Millisecond).ShouldNot(Receive())
		tick(lifecycle.ReadyCheckInterval)
		Eventually(result).Should(Receive(BeNil()))

		Expect(logger.Buffer()).To(gbytes.Say(`ready-check-failed.*not yet 1`))
		Expect(logger.Buffer()).To(gbytes.Say(`ready-check-failed.*not yet 2`))
		Expect(logger.Buffer()).To(gbytes.Say("ready-check-passed"))
	})

	It("fails with the last check output when the container stops while waiting", func() {
		gomock.InOrder(
			fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(running, nil),
			fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(nil, nil),
		)
		fakeRuncClient.EXPECT().ExecCommand(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(failCheck("connection refused"))

		waitReady()
		tick(lifecycle.ReadyCheckInterval)
		var err error
		Eventually(result).Should(Receive(&err))
		Expect(err).To(MatchError(ContainSubstring("container is not running")))
		Expect(err).To(MatchError(ContainSubstring("connection refused")))
	})

	It("fails when the container is stopped before it was ever seen running", func() {
		fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(&specs.State{Status: specs.StateStopped}, nil)

		Expect(runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)).To(MatchError(ContainSubstring("container is not running")))
	})

	It("returns an error when the container state cannot be read", func() {
		fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(nil, errors.New("runc exploded"))

		Expect(runcLifecycle.WaitReady(ctx, logger, bpmCfg, procCfg)).To(MatchError(ContainSubstring("runc exploded")))
	})

	It("stops waiting between attempts when the context is cancelled", func() {
		fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(running, nil).AnyTimes()
		fakeRuncClient.EXPECT().ExecCommand(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(failCheck("still starting"))

		waitReady()
		Eventually(fakeClock.WatcherCount).Should(Equal(1))
		cancel()

		var err error
		Eventually(result).Should(Receive(&err))
		Expect(err).To(MatchError(context.Canceled))
		Expect(err).To(MatchError(ContainSubstring("still starting")))
		Eventually(fakeClock.WatcherCount).Should(Equal(0))
	})

	It("stops a running ready_check when the context is cancelled", func() {
		fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(running, nil).AnyTimes()
		fakeRuncClient.EXPECT().ExecCommand(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(func(ctx context.Context, _ string, _ specs.Process, _ []string, _, _ io.Writer) error {
				<-ctx.Done()
				return ctx.Err()
			})

		waitReady()
		Consistently(result, 100*time.Millisecond).ShouldNot(Receive())
		cancel()
		Eventually(result).Should(Receive(MatchError(context.Canceled)))
	})

	It("caps the output kept from each ready_check attempt", func() {
		fakeRuncClient.EXPECT().ContainerState(gomock.Any()).Return(running, nil).AnyTimes()
		big := string(bytes.Repeat([]byte("x"), 4*lifecycle.MaxReadyCheckOutputBytes))
		fakeRuncClient.EXPECT().ExecCommand(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
			DoAndReturn(failCheck(big))

		waitReady()
		Eventually(logger.Buffer()).Should(gbytes.Say("output truncated"))
		Expect(len(logger.Buffer().Contents())).To(BeNumerically("<", 2*lifecycle.MaxReadyCheckOutputBytes))
		cancel()
		var err error
		Eventually(result).Should(Receive(&err))
		Expect(len(err.Error())).To(BeNumerically("<", 2*lifecycle.MaxReadyCheckOutputBytes))
	})
})
