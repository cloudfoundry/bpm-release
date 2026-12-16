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

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	yaml "gopkg.in/yaml.v3"

	"bpm/bosh"
	"bpm/runc/client"
)

type JobConfig struct {
	Processes []*ProcessConfig `yaml:"processes"`
}

type ProcessConfig struct {
	Name              string            `yaml:"name"`
	Executable        string            `yaml:"executable"`
	Args              []string          `yaml:"args"`
	Env               map[string]string `yaml:"env"`
	AdditionalVolumes []Volume          `yaml:"additional_volumes"`
	Capabilities      []string          `yaml:"capabilities"`
	EphemeralDisk     bool              `yaml:"ephemeral_disk"`
	Hooks             *Hooks            `yaml:"hooks,omitempty"`
	Limits            *Limits           `yaml:"limits"`
	PersistentDisk    bool              `yaml:"persistent_disk"`
	WorkDir           string            `yaml:"workdir"`
	Unsafe            *Unsafe           `yaml:"unsafe"`
	ShutdownSignal    string            `yaml:"shutdown_signal"`
	ReadyCheck        ReadyCheck        `yaml:"ready_check,omitempty"`
	ReadyTimeout      string            `yaml:"ready_timeout,omitempty"`
}

// ReadyCheck is the command BPM runs inside the container to decide that a
// process is ready. In bpm.yml it is either a single executable path or a
// list of an executable followed by its arguments. No shell is involved.
type ReadyCheck []string

func (r *ReadyCheck) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var path string
		if err := value.Decode(&path); err != nil {
			return err
		}
		*r = ReadyCheck{path}
		return nil
	case yaml.SequenceNode:
		var argv []string
		if err := value.Decode(&argv); err != nil {
			return err
		}
		*r = ReadyCheck(argv)
		return nil
	default:
		return fmt.Errorf("ready_check must be an executable path or a list of an executable and its arguments")
	}
}

// DefaultReadyTimeout is used when a process sets no ready_timeout. BPM does
// not enforce it; systemd units use it as TimeoutStartSec.
const DefaultReadyTimeout = 5 * time.Minute

func (c *ProcessConfig) ParseReadyTimeout() (time.Duration, error) {
	if c.ReadyTimeout == "" {
		return DefaultReadyTimeout, nil
	}
	d, err := time.ParseDuration(c.ReadyTimeout)
	if err != nil {
		return 0, fmt.Errorf("invalid ready_timeout %q: %w", c.ReadyTimeout, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("invalid ready_timeout %q: must be positive", c.ReadyTimeout)
	}
	return d, nil
}

type Limits struct {
	Memory       *string `yaml:"memory"`
	OpenFiles    *uint64 `yaml:"open_files"`
	Processes    *int64  `yaml:"processes"`
	CoreFileSize *uint64 `yaml:"core_file_size"`
}

type Hooks struct {
	PreStart string `yaml:"pre_start"`
}

type Volume struct {
	Path            string `yaml:"path"`
	Writable        bool   `yaml:"writable"`
	AllowExecutions bool   `yaml:"allow_executions"`
	MountOnly       bool   `yaml:"mount_only"`
	Shared          bool   `yaml:"shared"`
}

type Unsafe struct {
	Privileged          bool     `yaml:"privileged"`
	UnrestrictedVolumes []Volume `yaml:"unrestricted_volumes"`
	HostPidNamespace    bool     `yaml:"host_pid_namespace"`
}

func ParseJobConfig(configPath string) (*JobConfig, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}

	cfg := JobConfig{}

	err = yaml.Unmarshal(data, &cfg)
	if err != nil {
		return nil, err
	}

	return &cfg, nil
}

func (c *JobConfig) Validate(boshEnv *bosh.Env, defaultVolumes []string) error {
	for _, v := range c.Processes {
		if err := v.Validate(boshEnv, defaultVolumes); err != nil {
			return err
		}
	}

	return nil
}

func (c *ProcessConfig) Validate(boshEnv *bosh.Env, defaultVolumes []string) error {
	if c.Name == "" {
		return errors.New("invalid config: name")
	}

	if c.Executable == "" {
		return errors.New("invalid config: executable")
	}

	for _, vol := range c.AdditionalVolumes {
		volCleaned := filepath.Clean(vol.Path)
		if volCleaned != vol.Path {
			return fmt.Errorf("volume path must be canonical, expected %s but got %s", volCleaned, vol.Path)
		}

		if contains(defaultVolumes, volCleaned) {
			return fmt.Errorf(
				"invalid volume path: %s cannot conflict with default job data or store directories",
				vol.Path,
			)
		}

		if !pathIsIn(volCleaned, boshEnv.Root().External()) {
			return fmt.Errorf(
				"invalid volume path: %s must be within %s",
				vol.Path,
				boshEnv.Root().External(),
			)
		}
	}

	if c.ShutdownSignal != "" && c.ShutdownSignal != "TERM" && c.ShutdownSignal != "INT" {
		return fmt.Errorf(
			"shutdown signal should either be 'TERM' or 'INT' (or left unspecified), but got '%s'",
			c.ShutdownSignal)
	}

	if _, err := c.ParseReadyTimeout(); err != nil {
		return err
	}

	if c.ReadyCheck != nil && (len(c.ReadyCheck) == 0 || c.ReadyCheck[0] == "") {
		return errors.New("ready_check must name an executable")
	}

	return nil
}

func (c *ProcessConfig) ParseShutdownSignal() client.Signal {
	switch c.ShutdownSignal {
	case "INT":
		return client.Int
	default:
		return client.Term
	}
}

func (c *ProcessConfig) AddVolumes(
	volumes []string,
	boshEnv *bosh.Env,
	defaultVolumes []string,
) error {
	for _, volume := range volumes {
		fields := strings.Split(volume, ":")

		if len(fields) > 2 {
			return fmt.Errorf("invalid volume definition (format: <path>[:<options>]): %s", volume)
		}

		v := Volume{
			Path: fields[0],
		}

		if len(fields) == 2 {
			options := strings.Split(fields[1], ",")
			for _, option := range options {
				switch option {
				case "writable":
					v.Writable = true
				case "mount_only":
					v.MountOnly = true
				case "allow_executions":
					v.AllowExecutions = true
				case "shared":
					v.Shared = true
				default:
					return fmt.Errorf("invalid volume option: %s", option)
				}
			}
		}

		c.AdditionalVolumes = append(c.AdditionalVolumes, v)
	}

	return c.Validate(boshEnv, defaultVolumes)
}

// AddEnvVars allows additional environment variables to be added to a process
// configuration after parsing the configuration file. The environment
// variables take the form of "KEY=VALUE". If a key is specified multiple times
// then the last valeu wins.
func (c *ProcessConfig) AddEnvVars(
	env []string,
	boshEnv *bosh.Env,
	defaultVolumes []string,
) error {
	if c.Env == nil {
		c.Env = map[string]string{}
	}
	for _, e := range env {
		parts := strings.SplitN(e, "=", 2)
		if len(parts) < 2 {
			return fmt.Errorf("invalid envionment variable definition (format should be KEY=value): %q", e)
		}
		key, value := parts[0], parts[1]
		c.Env[key] = value
	}
	return c.Validate(boshEnv, defaultVolumes)
}

func contains(elements []string, s string) bool {
	for _, elem := range elements {
		if s == elem {
			return true
		}
	}

	return false
}

func pathIsIn(path string, prefixes ...string) bool {
	volParts := strings.Split(path, "/")

	for _, prefix := range prefixes {
		validParts := strings.Split(prefix, "/")

		if len(volParts) <= len(validParts) {
			continue
		}

		match := true
		for i, validPart := range validParts {
			if volParts[i] != validPart {
				match = false
				break
			}
		}

		if !match {
			continue
		}

		return true
	}

	return false
}
