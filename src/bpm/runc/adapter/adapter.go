// @AI-Generated
// Modified with AI assistance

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

package adapter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"code.cloudfoundry.org/bytefmt"
	"code.cloudfoundry.org/lager/v3"
	specs "github.com/opencontainers/runtime-spec/specs-go"
	"golang.org/x/sys/unix"

	"bpm/config"
	"bpm/hostlock"
	"bpm/runc/specbuilder"
	"bpm/safeio"
	"bpm/sysfeat"
)

const (
	resolvConfDir          = "/run/resolvconf"
	systemdResolvedConfDir = "/run/systemd/resolve"
	defaultLang            = "en_US.UTF-8"
)

// GlobFunc is a function which when given a file path pattern returns a list
// of paths or an error if the search failed.
type GlobFunc func(string) ([]string, error)

// MountShare makes a volume shared using its pinned file when provided.
// Mount-only volumes pass a nil file and use the configured path.
type MountShare func(path string, volume *os.File) error

type VolumeLocker interface {
	LockVolume(string) (hostlock.LockedLock, error)
}

type RuncAdapter struct {
	features       sysfeat.Features
	glob           GlobFunc
	shareMount     MountShare
	locker         VolumeLocker
	cgroupsPathFor func(containerID string) (string, error)
}

func NewRuncAdapter(features sysfeat.Features, glob GlobFunc, mountSharer MountShare, locker VolumeLocker, cgroupsPathFor func(containerID string) (string, error)) *RuncAdapter {
	return &RuncAdapter{
		features:       features,
		glob:           glob,
		shareMount:     mountSharer,
		locker:         locker,
		cgroupsPathFor: cgroupsPathFor,
	}
}

// CreateJobPrerequisites prepares the job directories and additional volumes
// and returns open stdout and stderr log files.
func (a *RuncAdapter) CreateJobPrerequisites(
	bpmCfg *config.BPMConfig,
	procCfg *config.ProcessConfig,
	user specs.User,
) (*os.File, *os.File, error) {
	err := os.MkdirAll(bpmCfg.PidDir().External(), 0700)
	if err != nil {
		return nil, nil, err
	}

	var dirsToCreate, pathsToChown []string
	for _, vol := range procCfg.AdditionalVolumes {
		if vol.Shared {
			if err := a.makeShared(vol); err != nil {
				return nil, nil, err
			}
		}

		if vol.MountOnly {
			continue
		}

		fi, err := lstatVolumePath(vol.Path)
		if os.IsNotExist(err) {
			dirsToCreate = append(dirsToCreate, vol.Path)
		} else if err != nil {
			return nil, nil, err
		} else {
			if fi.IsDir() && fi.Mode() != 0700 {
				if err := safeio.Lchmod(vol.Path, 0700); err != nil {
					return nil, nil, err
				}
			}
			pathsToChown = append(pathsToChown, vol.Path)
		}
	}

	dirsToCreate = append(
		dirsToCreate,
		bpmCfg.LogDir().External(),
		bpmCfg.SocketDir().External(),
		bpmCfg.TempDir().External(),
	)

	if procCfg.EphemeralDisk {
		dirsToCreate = append(dirsToCreate, bpmCfg.DataDir().External())
	}

	if procCfg.PersistentDisk {
		storeDir := bpmCfg.StoreDir().External()
		storeExists, err := checkDirExists(filepath.Dir(storeDir))
		if err != nil {
			return nil, nil, err
		}

		if !storeExists {
			return nil, nil, errors.New("requested persistent disk does not exist")
		}

		dirsToCreate = append(dirsToCreate, storeDir)
	}

	err = createDirs(dirsToCreate, user)
	if err != nil {
		return nil, nil, err
	}

	err = chownPaths(pathsToChown, user)
	if err != nil {
		return nil, nil, err
	}

	return createLogFiles(bpmCfg, user)
}

// lstatVolumePath inspects a volume path and rejects a symlink at the leaf.
func lstatVolumePath(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to configure additional volume at symlink %s", path)
	}
	return info, nil
}

func (a *RuncAdapter) makeShared(volume config.Volume) error {
	held, err := a.locker.LockVolume(volume.Path)
	if err != nil {
		return err
	}
	defer held.Unlock() //nolint:errcheck

	if volume.MountOnly {
		return a.shareMount(volume.Path, nil)
	}

	pinned, err := safeio.OpenVolume(volume.Path)
	if err != nil {
		return err
	}
	defer func() { _ = pinned.Close() }() //nolint:errcheck

	return a.shareMount(volume.Path, pinned)
}

func createDirs(dirs []string, user specs.User) error {
	for _, dir := range dirs {
		err := createDirFor(dir, int(user.UID), int(user.GID))
		if err != nil {
			return err
		}
	}

	return nil
}

func createDirFor(path string, uid, gid int) error {
	return safeio.MkdirAllChown(path, uid, gid)
}

func chownPaths(paths []string, user specs.User) error {
	for _, path := range paths {
		err := safeio.Lchown(path, int(user.UID), int(user.GID))
		if err != nil {
			return err
		}
	}

	return nil
}

func createLogFiles(bpmCfg *config.BPMConfig, user specs.User) (*os.File, *os.File, error) {
	files := make([]*os.File, 2)
	paths := []string{bpmCfg.Stdout().External(), bpmCfg.Stderr().External()}
	for i, path := range paths {
		f, err := safeio.OpenAppendChown(path, int(user.UID), int(user.GID), 0600)
		if err != nil {
			for j := 0; j < i; j++ {
				_ = files[j].Close() //nolint:errcheck
			}
			return nil, nil, err
		}
		files[i] = f
	}

	return files[0], files[1], nil
}

func (a *RuncAdapter) BuildSpec(
	logger lager.Logger,
	bpmCfg *config.BPMConfig,
	procCfg *config.ProcessConfig,
	user specs.User,
) (specs.Spec, error) {
	cwd := bpmCfg.JobDir().Internal()
	if procCfg.WorkDir != "" {
		cwd = procCfg.WorkDir
	}

	ms := newMountDedup(logger)
	mounts := systemIdentityMounts()

	resolveConfDirExists, err := checkDirExists(resolvConfDir)
	if err != nil {
		return specs.Spec{}, err
	}
	if resolveConfDirExists {
		mounts = append(mounts, IdentityMount(resolvConfDir))
	}

	systemdResolvedConfDirExists, err := checkDirExists(systemdResolvedConfDir)
	if err != nil {
		return specs.Spec{}, err
	}
	if systemdResolvedConfDirExists {
		mounts = append(mounts, IdentityMount(systemdResolvedConfDir))
	}

	// /lib64 is absent on some platforms (e.g. Ubuntu arm64).
	lib64Exists, err := checkDirExists("/lib64")
	if err != nil {
		return specs.Spec{}, err
	}
	if lib64Exists {
		mounts = append(mounts, IdentityMount("/lib64", AllowExec()))
	}

	ms.addMounts(mounts)
	boshMounts := boshMounts(bpmCfg, procCfg.EphemeralDisk, procCfg.PersistentDisk)
	ms.addMounts(boshMounts)
	ms.addMounts(userProvidedIdentityMounts(bpmCfg, procCfg.AdditionalVolumes))
	var deviceRules []specs.LinuxDeviceCgroup
	if procCfg.Unsafe != nil && len(procCfg.Unsafe.UnrestrictedVolumes) > 0 {
		expandUnrestrictedVolumes, err := a.globExpandVolumes(procCfg.Unsafe.UnrestrictedVolumes)
		if err != nil {
			return specs.Spec{}, err
		}
		filteredVolumes := filterVolumesUnderBoshMounts(boshMounts, expandUnrestrictedVolumes)
		for _, vol := range filteredVolumes {
			opts := volumeMountOptions(vol)

			// Only the destination is cleaned: cleaning the source could name a
			// different file when the path has a symlink followed by "..".
			dst := filepath.Clean(vol.Path)

			// A duplicate volume is dropped, so it gets no device rule either.
			if !ms.addMount(Mount(vol.Path, dst, opts...)) {
				continue
			}

			rule, err := deviceRule(vol)
			if err != nil {
				return specs.Spec{}, err
			}
			if rule != nil {
				ms.set[dst] = Mount(vol.Path, dst, append(opts, AllowDevices())...)
				deviceRules = append(deviceRules, *rule)
			}
		}
	}

	wrappedExe, wrappedArgs := wrapWithInit(bpmCfg, procCfg)

	spec := specbuilder.Build(
		specbuilder.WithRootFilesystem(bpmCfg.RootFSPath()),
		specbuilder.WithUser(user),
		specbuilder.WithProcess(
			wrappedExe,
			wrappedArgs,
			processEnvironment(procCfg.Env, bpmCfg),
			cwd,
		),
		specbuilder.WithCapabilities(processCapabilities(procCfg.Capabilities)),
		specbuilder.WithMounts(ms.mounts()),
		specbuilder.WithNamespace("ipc"),
		specbuilder.WithNamespace("mount"),
		specbuilder.WithNamespace("uts"),
	)

	if len(deviceRules) > 0 {
		specbuilder.Apply(spec, specbuilder.WithDeviceRules(deviceRules))
	}

	if procCfg.Limits != nil {
		if procCfg.Limits.Memory != nil {
			memLimit, err := bytefmt.ToBytes(*procCfg.Limits.Memory)
			if err != nil {
				return specs.Spec{}, err
			}

			specbuilder.Apply(spec, specbuilder.WithMemoryLimit(int64(memLimit), a.features))
		}

		if procCfg.Limits.Processes != nil {
			specbuilder.Apply(spec, specbuilder.WithPidLimit(*procCfg.Limits.Processes))
		}

		if procCfg.Limits.OpenFiles != nil {
			specbuilder.Apply(spec, specbuilder.WithOpenFileLimit(*procCfg.Limits.OpenFiles))
		}

		if procCfg.Limits.CoreFileSize != nil {
			specbuilder.Apply(spec, specbuilder.WithCoreFileSizeLimit(*procCfg.Limits.CoreFileSize))
		}
	}

	if procCfg.Unsafe == nil || !procCfg.Unsafe.HostPidNamespace {
		specbuilder.Apply(spec, specbuilder.WithNamespace("pid"))
	}

	if !a.features.SeccompSupported {
		specbuilder.Apply(spec, specbuilder.WithoutSeccomp())
	}

	if procCfg.Unsafe != nil && procCfg.Unsafe.Privileged {
		specbuilder.Apply(spec, specbuilder.WithPrivileged())
	}

	if a.cgroupsPathFor != nil {
		if cgroupsPath, err := a.cgroupsPathFor(bpmCfg.ContainerID()); err == nil {
			specbuilder.Apply(spec, specbuilder.WithCgroupsPath(cgroupsPath))
		}
	}

	return *spec, nil
}

func filterVolumesUnderBoshMounts(boshMounts []specs.Mount, unrestrictedVolumes []config.Volume) []config.Volume {
	var filteredVolumes []config.Volume
	for _, v := range unrestrictedVolumes {
		keep := true
		for _, m := range boshMounts {
			// Check to see whether the "directory parts" of the volume are a sub-set of and existing BPM-default
			// directory (that will already be mounted) so that we do not accidentally filter out mounts which
			// have a name that is a sub-string of the existing job. For example the job `service-metrics` should be
			// able to have an unrestricted volume mount of the `service-metrics-adapter` job directory.
			boshMountDirParts := strings.Split(m.Destination, fmt.Sprintf("%c", filepath.Separator))
			volumeDirParts := strings.Split(filepath.Clean(v.Path), fmt.Sprintf("%c", filepath.Separator))

			if len(boshMountDirParts) <= len(volumeDirParts) {
				volumeDirPartsPrefix := volumeDirParts[:len(boshMountDirParts)]
				if slices.Compare(boshMountDirParts, volumeDirPartsPrefix) == 0 {
					keep = false
				}
			}
		}

		if keep {
			filteredVolumes = append(filteredVolumes, v)
		}
	}

	return filteredVolumes
}

func wrapWithInit(bpmCfg *config.BPMConfig, procCfg *config.ProcessConfig) (string, []string) {
	exe := bpmCfg.TiniPath()
	args := append([]string{"-w", "-s", "--", procCfg.Executable}, procCfg.Args...)
	return exe, args
}

func systemIdentityMounts() []specs.Mount {
	mounts := []specs.Mount{
		IdentityMount("/bin", AllowExec()),
		IdentityMount("/etc", AllowExec()),
		IdentityMount("/lib", AllowExec()),
		IdentityMount("/sbin", AllowExec()),
		IdentityMount("/usr", AllowExec()),
	}

	return mounts
}

func boshMounts(bpmCfg *config.BPMConfig, mountData, mountStore bool) []specs.Mount {
	jobDir := bpmCfg.JobDir()
	logDir := bpmCfg.LogDir()
	tmpDir := bpmCfg.TempDir()
	packageDir := bpmCfg.PackageDir()
	dataPackageDir := bpmCfg.DataPackageDir()

	mounts := []specs.Mount{
		Mount(tmpDir.External(), "/tmp", WithRecursiveBind(), AllowWrites()),
		Mount(tmpDir.External(), "/var/tmp", WithRecursiveBind(), AllowWrites()),
		Mount(tmpDir.External(), tmpDir.Internal(), WithRecursiveBind(), AllowWrites()),
		Mount(dataPackageDir.External(), dataPackageDir.Internal(), AllowExec()),
		Mount(packageDir.External(), packageDir.Internal(), AllowExec()),
		Mount(jobDir.External(), jobDir.Internal(), AllowExec()),
		Mount(logDir.External(), logDir.Internal(), WithRecursiveBind(), AllowWrites()),
	}

	if mountData {
		dataDir := bpmCfg.DataDir()
		mounts = append(mounts, Mount(dataDir.External(), dataDir.Internal(), WithRecursiveBind(), AllowWrites()))
	}

	if mountStore {
		storeDir := bpmCfg.StoreDir()
		mounts = append(mounts, Mount(storeDir.External(), storeDir.Internal(), WithRecursiveBind(), AllowWrites()))
	}

	return mounts
}

func (a *RuncAdapter) globExpandVolumes(volumes []config.Volume) ([]config.Volume, error) {
	var expandedVolumes []config.Volume

	for _, volume := range volumes {
		matches, err := a.glob(volume.Path)
		if err != nil {
			return nil, err
		}

		for _, match := range matches {
			v := volume
			v.Path = match
			expandedVolumes = append(expandedVolumes, v)
		}
	}

	return expandedVolumes, nil
}

func userProvidedIdentityMounts(bpmCfg *config.BPMConfig, volumes []config.Volume) []specs.Mount {
	var mounts []specs.Mount

	for _, vol := range volumes {
		mounts = append(mounts, IdentityMount(vol.Path, volumeMountOptions(vol)...))
	}

	return mounts
}

func volumeMountOptions(vol config.Volume) []MountOption {
	opts := []MountOption{WithRecursiveBind()}

	if vol.AllowExecutions {
		opts = append(opts, AllowExec())
	}

	if vol.Writable {
		opts = append(opts, AllowWrites())
	}

	return opts
}

// deviceRule returns a device cgroup rule allowing the volume's device when
// the volume is a character or block device on the host, and nil otherwise.
// runc only allows a few standard devices (null, zero, tty, ...), so a device
// that is bind-mounted into the container cannot be opened without a rule.
func deviceRule(vol config.Volume) (*specs.LinuxDeviceCgroup, error) {
	var st unix.Stat_t
	if err := unix.Stat(vol.Path, &st); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to stat unrestricted volume %s: %w", vol.Path, err)
	}

	var deviceType string
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFCHR:
		deviceType = "c"
	case unix.S_IFBLK:
		deviceType = "b"
	default:
		return nil, nil
	}

	access := "r"
	if vol.Writable {
		access = "rw"
	}

	major := int64(unix.Major(uint64(st.Rdev)))
	minor := int64(unix.Minor(uint64(st.Rdev)))

	return &specs.LinuxDeviceCgroup{
		Allow:  true,
		Type:   deviceType,
		Major:  &major,
		Minor:  &minor,
		Access: access,
	}, nil
}

func processEnvironment(env map[string]string, cfg *config.BPMConfig) []string {
	var environ []string

	for k, v := range env {
		environ = append(environ, fmt.Sprintf("%s=%s", k, v))
	}

	if _, ok := env["TMPDIR"]; !ok {
		environ = append(environ, fmt.Sprintf("TMPDIR=%s", cfg.TempDir().Internal()))
	}

	if _, ok := env["LANG"]; !ok {
		environ = append(environ, fmt.Sprintf("LANG=%s", defaultLang))
	}

	if _, ok := env["PATH"]; !ok {
		environ = append(environ, fmt.Sprintf("PATH=%s", defaultPath(cfg)))
	}

	if _, ok := env["HOME"]; !ok {
		environ = append(environ, fmt.Sprintf("HOME=%s", cfg.DataDir().Internal()))
	}

	return environ
}

func processCapabilities(caps []string) []string {
	var capsWithPrefix []string

	for _, cap := range caps {
		capsWithPrefix = append(capsWithPrefix, fmt.Sprintf("CAP_%s", cap))
	}

	return capsWithPrefix
}

func checkDirExists(dir string) (bool, error) {
	_, err := os.Stat(dir)
	if err == nil {
		return true, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}

	return false, nil
}

func defaultPath(cfg *config.BPMConfig) string {
	defaultPathTmpl := "%s:/usr/local/bin:/usr/local/sbin:/usr/bin:/usr/sbin:/bin:/sbin:."
	return fmt.Sprintf(defaultPathTmpl, cfg.JobDir().Join("bin").Internal())
}
