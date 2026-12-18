// Copyright (C) 2018-Present CloudFoundry.org Foundation, Inc. All rights reserved.
//
// This program and the accompanying materials are made available under
// the terms of the under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package config_test

import (
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	yaml "gopkg.in/yaml.v3"

	"bpm/bosh"
	"bpm/config"
)

var _ = Describe("ready_check and ready_timeout", func() {
	parse := func(yml string) *config.JobConfig {
		p := filepath.Join(GinkgoT().TempDir(), "bpm.yml")
		Expect(os.WriteFile(p, []byte(yml), 0600)).To(Succeed())
		cfg, err := config.ParseJobConfig(p)
		Expect(err).NotTo(HaveOccurred())
		return cfg
	}

	It("parses ready_check and ready_timeout", func() {
		cfg := parse("processes:\n- name: a\n  executable: /bin/a\n  ready_check: {executable: /bin/wait}\n  ready_timeout: 90s\n")
		Expect(cfg.Processes[0].ReadyCheck).To(Equal(&config.ReadyCheck{Executable: "/bin/wait"}))
		Expect(cfg.Processes[0].ReadyCheck.Command()).To(Equal([]string{"/bin/wait"}))
		d, err := cfg.Processes[0].ParseReadyTimeout()
		Expect(err).NotTo(HaveOccurred())
		Expect(d).To(Equal(90 * time.Second))
	})

	It("defaults ready_timeout to 5m and ready_check to empty", func() {
		cfg := parse("processes:\n- name: a\n  executable: /bin/a\n")
		Expect(cfg.Processes[0].ReadyCheck).To(BeNil())
		d, err := cfg.Processes[0].ParseReadyTimeout()
		Expect(err).NotTo(HaveOccurred())
		Expect(d).To(Equal(5 * time.Minute))
	})

	It("parses ready_check as an executable with arguments", func() {
		cfg := parse("processes:\n- name: a\n  executable: /bin/a\n  ready_check: {executable: /bin/check, args: [--port, \"8080\"]}\n")
		Expect(cfg.Processes[0].ReadyCheck.Command()).To(Equal([]string{"/bin/check", "--port", "8080"}))
		Expect(cfg.Processes[0].Validate(bosh.NewEnv(""), nil)).To(Succeed())
	})

	It("rejects a ready_check without an executable", func() {
		for _, v := range []string{"{}", `{executable: ""}`, "{args: [x]}"} {
			cfg := parse("processes:\n- name: a\n  executable: /bin/a\n  ready_check: " + v + "\n")
			Expect(cfg.Processes[0].Validate(bosh.NewEnv(""), nil)).To(HaveOccurred(), v)
		}
	})

	It("round-trips a marshalled config without a ready_check", func() {
		data, err := yaml.Marshal(&config.JobConfig{Processes: []*config.ProcessConfig{{Name: "a", Executable: "/bin/a"}}})
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).NotTo(ContainSubstring("ready_check"))
		Expect(string(data)).NotTo(ContainSubstring("ready_timeout"))

		cfg := parse(string(data))
		Expect(cfg.Processes[0].ReadyCheck).To(BeNil())
		Expect(cfg.Validate(bosh.NewEnv(""), nil)).To(Succeed())
	})

	It("rejects a bare-path or list ready_check", func() {
		for _, v := range []string{"/bin/wait", "[/bin/wait]"} {
			p := filepath.Join(GinkgoT().TempDir(), "bpm.yml")
			Expect(os.WriteFile(p, []byte("processes:\n- name: a\n  executable: /bin/a\n  ready_check: "+v+"\n"), 0600)).To(Succeed())
			_, err := config.ParseJobConfig(p)
			Expect(err).To(MatchError(ContainSubstring("ready_check must be a mapping")), v)
		}
	})

	It("rejects an unparseable or non-positive ready_timeout", func() {
		for _, v := range []string{"soon", "300", "0s", "-5s"} {
			cfg := parse("processes:\n- name: a\n  executable: /bin/a\n  ready_timeout: " + v + "\n")
			Expect(cfg.Validate(bosh.NewEnv(""), nil)).To(HaveOccurred(), v)
		}
	})
})
