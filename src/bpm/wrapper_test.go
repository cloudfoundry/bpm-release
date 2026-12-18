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

package bpm_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// A systemd unit runs /var/vcap/jobs/bpm/bin/bpm as its main process. With
// Type=notify and NotifyAccess=main, systemd only accepts READY=1 from that
// PID, and KillMode=mixed sends SIGTERM only to it, so a wrapper script must
// exec bpm rather than run it as a child.
var _ = DescribeTable("bpm wrapper scripts",
	func(wrapper, target string) {
		contents, err := os.ReadFile(filepath.Join("..", "..", "jobs", "bpm", "templates", wrapper))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(contents)).To(ContainSubstring(target))

		dir := GinkgoT().TempDir()
		fakeBPM := filepath.Join(dir, "bpm")
		Expect(os.WriteFile(fakeBPM, []byte("#!/bin/sh\necho \"$$ $*\"\n"), 0700)).To(Succeed())
		script := filepath.Join(dir, "wrapper-"+wrapper)
		Expect(os.WriteFile(script, []byte(strings.ReplaceAll(string(contents), target, fakeBPM)), 0700)).To(Succeed())

		cmd := exec.Command("bash", script, "run", "--systemd", "job")
		output, err := cmd.Output()
		Expect(err).NotTo(HaveOccurred())
		fields := strings.Fields(string(output))
		Expect(fields).To(HaveLen(4))
		Expect(fields[1:]).To(Equal([]string{"run", "--systemd", "job"}))
		Expect(fields[0]).To(Equal(strconv.Itoa(cmd.Process.Pid)), "bpm must replace the wrapper process (exec)")
	},
	Entry("job template bin/bpm", "bpm", "/var/vcap/packages/bpm/bin/bpm"),
	Entry("stemcell /usr/bin/bpm", "bpm-wrapper", "/usr/libexec/bpm/bin/bpm"),
)
