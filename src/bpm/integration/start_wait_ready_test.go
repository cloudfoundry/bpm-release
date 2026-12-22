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

package integration_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"
	"github.com/onsi/gomega/gexec"

	"bpm/hostlock"
	"bpm/integration/sandbox"
)

var _ = Describe("bpm start --wait-ready", func() {
	const proc = "server"

	var (
		s      *sandbox.Sandbox
		job    string
		marker string
	)

	// writeConfig makes a job whose process sleeps and, if checkScript is not
	// empty, has a ready_check running that script inside the container.
	writeConfig := func(workloadArgs, checkScript string) {
		checkPath := filepath.Join(s.Path("jobs", job), "bin", "ready-check")
		Expect(os.MkdirAll(filepath.Dir(checkPath), 0755)).To(Succeed())
		Expect(os.WriteFile(checkPath, []byte("#!/bin/sh\n"+checkScript+"\n"), 0755)).To(Succeed())

		config := fmt.Sprintf("processes:\n- name: %s\n  executable: /bin/sleep\n  args: [%s]\n", proc, workloadArgs)
		if checkScript != "" {
			config += fmt.Sprintf("  ready_check: {executable: /var/vcap/jobs/%s/bin/ready-check}\n", job)
		}
		configPath := s.Path("jobs", job, "config", "bpm.yml")
		Expect(os.MkdirAll(filepath.Dir(configPath), 0755)).To(Succeed())
		Expect(os.WriteFile(configPath, []byte(config), 0600)).To(Succeed())
	}

	// readyWhenMarkerExists is a ready_check that passes once the test creates marker.
	readyWhenMarkerExists := func() string {
		return fmt.Sprintf("echo waiting-for-marker; test -f /var/vcap/sys/log/%s/ready", job)
	}

	start := func(args ...string) *gexec.Session {
		session, err := gexec.Start(s.BPMCmd(append([]string{"start"}, append(args, job, "-p", proc)...)...), GinkgoWriter, GinkgoWriter)
		Expect(err).NotTo(HaveOccurred())
		return session
	}

	bpmLog := func() string {
		contents, _ := os.ReadFile(s.Path("sys", "log", job, "bpm.log")) //nolint:errcheck
		return string(contents)
	}

	containerState := func() string {
		out, err := s.BPMCmd("list").CombinedOutput()
		if err != nil {
			return ""
		}
		return string(out)
	}

	BeforeEach(func() {
		s = sandbox.New(GinkgoTB())
		job = uniqueJobName("wait-ready")
		marker = s.Path("sys", "log", job, "ready")
	})

	AfterEach(func() {
		stop, err := gexec.Start(s.BPMCmd("stop", job, "-p", proc), GinkgoWriter, GinkgoWriter)
		Expect(err).NotTo(HaveOccurred())
		Eventually(stop, 30*time.Second).Should(gexec.Exit())
		s.Cleanup()
	})

	It("returns only after the ready_check passes", func() {
		writeConfig("60", readyWhenMarkerExists())

		session := start("--wait-ready")
		Eventually(containerState).Should(MatchRegexp(job + `\.` + proc + `\s+\d+\s+running`))
		Consistently(session, 2500*time.Millisecond).ShouldNot(gexec.Exit())

		Expect(os.WriteFile(marker, nil, 0644)).To(Succeed())
		Eventually(session, 5*time.Second).Should(gexec.Exit(0))
		Expect(containerState()).To(MatchRegexp(job + `\.` + proc + `\s+\d+\s+running`))

		Expect(bpmLog()).To(ContainSubstring("ready-check-failed"))
		Expect(bpmLog()).To(ContainSubstring("waiting-for-marker"))
		Expect(bpmLog()).To(ContainSubstring("ready-check-passed"))
	})

	It("returns once the container is running when the process has no ready_check", func() {
		writeConfig("60", "")

		session := start("--wait-ready")
		Eventually(session, 5*time.Second).Should(gexec.Exit(0))
		Expect(containerState()).To(MatchRegexp(job + `\.` + proc + `\s+\d+\s+running`))
	})

	It("exits 143 with the last check output when told to terminate before the check passes", func() {
		writeConfig("60", "echo check-says-no >&2; exit 1")

		session := start("--wait-ready")
		Eventually(bpmLog).Should(ContainSubstring("check-says-no"))
		Consistently(session).ShouldNot(gexec.Exit())

		Expect(session.Command.Process.Signal(syscall.SIGTERM)).To(Succeed())
		Eventually(session, 5*time.Second).Should(gexec.Exit(143))
		Expect(session.Err).To(gbytes.Say("check-says-no"))
	})

	It("exits 130 on SIGINT before the check passes", func() {
		writeConfig("60", "exit 1")

		session := start("--wait-ready")
		Eventually(bpmLog).Should(ContainSubstring("ready-check-failed"))

		Expect(session.Command.Process.Signal(syscall.SIGINT)).To(Succeed())
		Eventually(session, 5*time.Second).Should(gexec.Exit(130))
	})

	It("stops a ready_check that is still running when told to terminate", func() {
		writeConfig("60", "echo hanging; exec sleep 600")

		session := start("--wait-ready")
		Eventually(bpmLog).Should(ContainSubstring("running-ready-check"))

		Expect(session.Command.Process.Signal(syscall.SIGTERM)).To(Succeed())
		Eventually(session, 5*time.Second).Should(gexec.Exit(143))
	})

	It("fails when the process exits before it is ready", func() {
		writeConfig("2", "exit 1")

		session := start("--wait-ready")
		Eventually(session, 15*time.Second).Should(gexec.Exit(1))
		Expect(session.Err).To(gbytes.Say("not running"))
	})

	Describe("the lifecycle lock", func() {
		It("is free while waiting, and bpm stop during the wait makes it fail", func() {
			writeConfig("60", "exit 1")

			session := start("--wait-ready")
			Eventually(bpmLog).Should(ContainSubstring("ready-check-failed"))

			acquired := make(chan hostlock.LockedLock, 1)
			go func() {
				defer GinkgoRecover()
				lock, err := hostlock.NewHandle(s.Path("data", "bpm", "locks")).LockJob(job, proc)
				Expect(err).NotTo(HaveOccurred())
				acquired <- lock
			}()
			var lock hostlock.LockedLock
			Eventually(acquired, 5*time.Second).Should(Receive(&lock))
			Expect(lock.Unlock()).To(Succeed())
			Expect(session).NotTo(gexec.Exit())

			stop, err := gexec.Start(s.BPMCmd("stop", job, "-p", proc), GinkgoWriter, GinkgoWriter)
			Expect(err).NotTo(HaveOccurred())
			Eventually(stop, 30*time.Second).Should(gexec.Exit(0))
			Eventually(session, 5*time.Second).Should(gexec.Exit(1))
		})
	})

	Context("when the process is already running", func() {
		It("waits for it to become ready without starting it again", func() {
			writeConfig("60", readyWhenMarkerExists())

			Eventually(start(), 10*time.Second).Should(gexec.Exit(0))
			pidBefore, err := s.BPMCmd("pid", job, "-p", proc).Output()
			Expect(err).NotTo(HaveOccurred())

			session := start("--wait-ready")
			Eventually(bpmLog).Should(ContainSubstring("process-already-running"))
			Consistently(session, 2500*time.Millisecond).ShouldNot(gexec.Exit())

			Expect(os.WriteFile(marker, nil, 0644)).To(Succeed())
			Eventually(session, 5*time.Second).Should(gexec.Exit(0))

			pidAfter, err := s.BPMCmd("pid", job, "-p", proc).Output()
			Expect(err).NotTo(HaveOccurred())
			Expect(pidAfter).To(Equal(pidBefore))
		})
	})

	Context("the pid file", func() {
		pidFile := func() string { return s.Path("sys", "run", "bpm", job, proc+".pid") }

		runcStatePid := func() string {
			out, err := s.BPMCmd("pid", job, "-p", proc).Output()
			Expect(err).NotTo(HaveOccurred())
			return strings.TrimSpace(string(out))
		}

		It("names the container init and is owned by root", func() {
			writeConfig("60", "")
			Eventually(start("--wait-ready"), 10*time.Second).Should(gexec.Exit(0))

			contents, err := os.ReadFile(pidFile())
			Expect(err).NotTo(HaveOccurred())
			Expect(strings.TrimSpace(string(contents))).To(Equal(runcStatePid()))

			info, err := os.Stat(pidFile())
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Sys().(*syscall.Stat_t).Uid).To(BeZero())
			Expect(info.Mode().Perm()).To(Equal(os.FileMode(0644)))
		})

		DescribeTable("on an already running process, is rewritten when",
			func(damage func()) {
				writeConfig("60", "")
				Eventually(start(), 10*time.Second).Should(gexec.Exit(0))
				damage()

				Eventually(start("--wait-ready"), 10*time.Second).Should(gexec.Exit(0))

				contents, err := os.ReadFile(pidFile())
				Expect(err).NotTo(HaveOccurred())
				Expect(strings.TrimSpace(string(contents))).To(Equal(runcStatePid()))
				Expect(bpmLog()).To(ContainSubstring("rewriting-pidfile"))
			},
			Entry("it is missing", func() { Expect(os.Remove(pidFile())).To(Succeed()) }),
			Entry("it is stale", func() { Expect(os.WriteFile(pidFile(), []byte("1"), 0644)).To(Succeed()) }),
		)
	})

	Context("without --wait-ready", func() {
		It("returns as soon as the process is started, ignoring ready_check", func() {
			writeConfig("60", "exit 1")

			Eventually(start(), 10*time.Second).Should(gexec.Exit(0))
			Expect(containerState()).To(MatchRegexp(job + `\.` + proc + `\s+\d+\s+running`))
			Expect(bpmLog()).NotTo(ContainSubstring("ready-check"))
		})
	})
})
