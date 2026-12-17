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
	"sort"
	"strings"
	"syscall"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"code.cloudfoundry.org/bytefmt"
	"code.cloudfoundry.org/lager/v3/lagertest"
	"github.com/onsi/gomega/types"
	"github.com/opencontainers/runtime-spec/specs-go"

	"bpm/bosh"
	"bpm/config"
	"bpm/hostlock"
	"bpm/runc/specbuilder"
	"bpm/sysfeat"
)

var _ = Describe("RuncAdapter", func() {
	var (
		runcAdapter *RuncAdapter

		jobName,
		procName,
		systemRoot string
		user     specs.User
		features sysfeat.Features

		bpmCfg  *config.BPMConfig
		procCfg *config.ProcessConfig
		logger  *lagertest.TestLogger

		mountSharer  *fakeMountSharer
		volumeLocker *fakeVolumeLocker

		cgroupsPathForFn func(containerID string) (string, error)
	)

	BeforeEach(func() {
		logger = lagertest.NewTestLogger("adapter")
		features = sysfeat.Features{}

		jobName = "example"
		procName = "server"
		user = specs.User{UID: 200, GID: 300, Username: "vcap"}

		var err error
		systemRoot, err = os.MkdirTemp("", "runc-adapter-system-files")
		Expect(err).NotTo(HaveOccurred())
		boshEnv := bosh.NewEnv(systemRoot)

		bpmCfg = config.NewBPMConfig(boshEnv, jobName, procName)

		// Pre-create a directory with wrong permissions
		Expect(os.MkdirAll(filepath.Join(systemRoot, "some", "directory"), 0600)).To(Succeed())

		procCfg = &config.ProcessConfig{
			AdditionalVolumes: []config.Volume{
				{Path: filepath.Join(systemRoot, "some", "directory")},
				{Path: filepath.Join(systemRoot, "another", "location")},
			},
		}

		Expect(os.MkdirAll(filepath.Join(systemRoot, "store"), 0700)).To(Succeed())

		mountSharer = &fakeMountSharer{}
		volumeLocker = &fakeVolumeLocker{}

		cgroupsPathForFn = func(containerID string) (string, error) {
			return "", fmt.Errorf("not on cgroup v2")
		}
	})

	JustBeforeEach(func() {
		// Most tests in this file do not use globs in their volume paths, and
		// we do not want to depend on filesystem state for these tests.
		identityGlob := func(pattern string) ([]string, error) {
			return []string{pattern}, nil
		}
		runcAdapter = NewRuncAdapter(features, identityGlob, mountSharer.MakeShared, volumeLocker, cgroupsPathForFn)
	})

	AfterEach(func() {
		Expect(os.RemoveAll(systemRoot)).To(Succeed())
	})

	Describe("CreateJobPrerequisites", func() {
		It("creates the job prerequisites", func() {
			stdout, stderr, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
			Expect(err).NotTo(HaveOccurred())

			// PID Directory
			pidDirInfo, err := os.Stat(bpmCfg.PidDir().External())
			Expect(err).NotTo(HaveOccurred())
			Expect(pidDirInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
			Expect(pidDirInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(0)))
			Expect(pidDirInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(0)))

			// Log Directory
			logDirInfo, err := os.Stat(bpmCfg.LogDir().External())
			Expect(err).NotTo(HaveOccurred())
			Expect(logDirInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
			Expect(logDirInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(200)))
			Expect(logDirInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(300)))

			// Log Directory
			socketDirInfo, err := os.Stat(bpmCfg.SocketDir().External())
			Expect(err).NotTo(HaveOccurred())
			Expect(socketDirInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
			Expect(socketDirInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(200)))
			Expect(socketDirInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(300)))

			// Stdout Log File
			Expect(stdout.Name()).To(Equal(bpmCfg.Stdout().External()))
			stdoutInfo, err := stdout.Stat()
			Expect(err).NotTo(HaveOccurred())
			Expect(stdoutInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0600)))
			Expect(stdoutInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(200)))
			Expect(stdoutInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(300)))

			// Stderr Log File
			Expect(stderr.Name()).To(Equal(bpmCfg.Stderr().External()))
			stderrInfo, err := stderr.Stat()
			Expect(err).NotTo(HaveOccurred())
			Expect(stderrInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0600)))
			Expect(stderrInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(200)))
			Expect(stderrInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(300)))

			// Data Directory should not be writable
			dataDirInfo, err := os.Stat(bpmCfg.DataDir().External())
			Expect(err).NotTo(HaveOccurred())
			Expect(dataDirInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
			Expect(dataDirInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(0)))
			Expect(dataDirInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(0)))

			// Store Directory
			Expect(bpmCfg.StoreDir().External()).NotTo(BeADirectory())
			Expect(bpmCfg.StoreDir().External()).NotTo(BeAnExistingFile())

			// TMP Directory
			tmpDirInfo, err := os.Stat(bpmCfg.TempDir().External())
			Expect(err).NotTo(HaveOccurred())
			Expect(tmpDirInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
			Expect(tmpDirInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(200)))
			Expect(tmpDirInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(300)))

			//AdditionalVolumes
			for _, vol := range procCfg.AdditionalVolumes {
				volDirInfo, err := os.Stat(vol.Path)
				Expect(err).NotTo(HaveOccurred())
				Expect(volDirInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
				Expect(volDirInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(200)))
				Expect(volDirInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(300)))
			}
		})

		Context("when a volume provided is a regular file", func() {
			var tempFilePath string

			BeforeEach(func() {
				f, err := os.CreateTemp(systemRoot, "temp-file")
				Expect(err).NotTo(HaveOccurred())
				defer f.Close() //nolint:errcheck

				tempFilePath = f.Name()

				_, err = f.Write([]byte("some data"))
				Expect(err).NotTo(HaveOccurred())

				procCfg.AdditionalVolumes = append(procCfg.AdditionalVolumes, config.Volume{
					Path: tempFilePath,
				})
			})

			It("only chowns the file to be owned by vcap", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				info, err := os.Stat(tempFilePath)
				Expect(err).NotTo(HaveOccurred())

				Expect(info.IsDir()).To(BeFalse())
				Expect(info.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(200)))
				Expect(info.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(300)))
			})
		})

		Context("when an additional volume provided is a symlink", func() {
			var (
				sentinelFile string
				symlinkPath  string
			)

			BeforeEach(func() {
				sentinelFile = filepath.Join(systemRoot, "sentinel.target")
				Expect(os.WriteFile(sentinelFile, []byte("protected"), 0600)).To(Succeed())

				linkDir := filepath.Join(systemRoot, "vcap-owned")
				Expect(os.Mkdir(linkDir, 0755)).To(Succeed())
				if os.Getuid() == 0 {
					Expect(os.Chown(linkDir, int(user.UID), int(user.GID))).To(Succeed())
				}
				symlinkPath = filepath.Join(linkDir, "symlink-vol")
				Expect(os.Symlink(sentinelFile, symlinkPath)).To(Succeed())

				procCfg.AdditionalVolumes = append(procCfg.AdditionalVolumes, config.Volume{
					Path: symlinkPath,
				})
			})

			It("refuses to configure the volume and does not modify the target", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("refusing to configure additional volume at symlink"))

				contents, readErr := os.ReadFile(sentinelFile)
				Expect(readErr).NotTo(HaveOccurred())
				Expect(string(contents)).To(Equal("protected"))
			})

			It("leaves the target file's UID and GID unchanged", func() {
				if os.Getuid() != 0 {
					Skip("requires root to request a different file owner")
				}

				before, err := os.Stat(sentinelFile)
				Expect(err).NotTo(HaveOccurred())
				owner := before.Sys().(*syscall.Stat_t)
				Expect(user.UID).NotTo(Equal(owner.Uid))
				Expect(user.GID).NotTo(Equal(owner.Gid))

				_, _, err = runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).To(MatchError(ContainSubstring("refusing to configure additional volume at symlink")))

				after, err := os.Stat(sentinelFile)
				Expect(err).NotTo(HaveOccurred())
				Expect(after.Sys().(*syscall.Stat_t).Uid).To(Equal(owner.Uid))
				Expect(after.Sys().(*syscall.Stat_t).Gid).To(Equal(owner.Gid))
			})

			Context("when the volume is shared", func() {
				BeforeEach(func() {
					procCfg.AdditionalVolumes[len(procCfg.AdditionalVolumes)-1].Shared = true
				})

				It("rejects the volume before calling the mount sharer", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(MatchError(ContainSubstring("refusing to share symlink")))
					Expect(mountSharer.sharedMounts).To(BeEmpty())
				})

				Context("when the volume is mount only", func() {
					BeforeEach(func() {
						procCfg.AdditionalVolumes[len(procCfg.AdditionalVolumes)-1].MountOnly = true
					})

					It("passes the volume to the mount sharer", func() {
						_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
						Expect(err).NotTo(HaveOccurred())
						Expect(mountSharer.sharedMounts).To(ConsistOf(symlinkPath))
						Expect(mountSharer.pinnedVolumes).To(BeEmpty())
					})
				})
			})
		})

		Context("when an additional volume is a symlink to the job directory", func() {
			var jobsDir, target, link string

			ownership := func(path string, follow bool) *syscall.Stat_t {
				stat := os.Stat
				if !follow {
					stat = os.Lstat
				}
				info, err := stat(path)
				Expect(err).NotTo(HaveOccurred())
				return info.Sys().(*syscall.Stat_t)
			}

			BeforeEach(func() {
				if os.Getuid() != 0 {
					Skip("must run as root to control the ownership the trust check keys off")
				}

				target = filepath.Join(systemRoot, "data", "jobs", "observability-store", "sha")
				Expect(os.MkdirAll(target, 0755)).To(Succeed())
				Expect(os.WriteFile(filepath.Join(target, "release-content"), []byte("data"), 0644)).To(Succeed())

				jobsDir = filepath.Join(systemRoot, "jobs")
				Expect(os.Mkdir(jobsDir, 0755)).To(Succeed())
				link = filepath.Join(jobsDir, "observability-store")
				Expect(os.Symlink(target, link)).To(Succeed())

				procCfg.AdditionalVolumes = append(procCfg.AdditionalVolumes, config.Volume{Path: link, Writable: true})
			})

			It("chowns the target to the job user and sets mode 0700", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				Expect(ownership(target, true).Uid).To(Equal(user.UID))
				Expect(ownership(target, true).Gid).To(Equal(user.GID))
				info, err := os.Stat(target)
				Expect(err).NotTo(HaveOccurred())
				Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))

				linkInfo, err := os.Lstat(link)
				Expect(err).NotTo(HaveOccurred())
				Expect(linkInfo.Mode() & os.ModeSymlink).NotTo(BeZero())
				Expect(ownership(link, false).Uid).To(Equal(uint32(0)))
			})

			Context("when the volume is shared", func() {
				BeforeEach(func() {
					procCfg.AdditionalVolumes[len(procCfg.AdditionalVolumes)-1].Shared = true
				})

				It("pins the resolved target for the mount sharer", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())

					Expect(mountSharer.sharedMounts).To(ConsistOf(link))
					Expect(mountSharer.pinnedVolumes).To(HaveLen(1))
					targetInfo, err := os.Stat(target)
					Expect(err).NotTo(HaveOccurred())
					Expect(os.SameFile(mountSharer.pinnedVolumes[0], targetInfo)).To(BeTrue())
				})
			})

			Context("when a pre-start chown -R made the job user own the symlink", func() {
				BeforeEach(func() {
					Expect(os.Lchown(link, int(user.UID), int(user.GID))).To(Succeed())
					procCfg.AdditionalVolumes = append(procCfg.AdditionalVolumes, config.Volume{
						Path:            filepath.Join(link, "tmp"),
						Writable:        true,
						AllowExecutions: true,
					})
				})

				It("chowns the target and the nested volume below the symlink to the job user", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())

					for _, dir := range []string{target, filepath.Join(target, "tmp")} {
						Expect(ownership(dir, false).Uid).To(Equal(user.UID))
						Expect(ownership(dir, false).Gid).To(Equal(user.GID))
						info, err := os.Lstat(dir)
						Expect(err).NotTo(HaveOccurred())
						Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
					}
				})
			})

			for _, linkOwner := range []string{"root", "the job user"} {
				Context("when "+linkOwner+" owns the symlink and the job user owns its parent", func() {
					BeforeEach(func() {
						Expect(os.Chown(jobsDir, int(user.UID), int(user.GID))).To(Succeed())
						if linkOwner != "root" {
							Expect(os.Lchown(link, int(user.UID), int(user.GID))).To(Succeed())
						}
					})

					It("refuses the volume and leaves the target unchanged", func() {
						_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
						Expect(err).To(MatchError(ContainSubstring("refusing to configure additional volume at symlink " + link)))
						Expect(ownership(target, true).Uid).To(Equal(uint32(0)))
					})
				})
			}

			Context("when the symlink's parent is sticky and world-writable", func() {
				BeforeEach(func() {
					Expect(os.Chmod(jobsDir, 01777)).To(Succeed())
				})

				It("refuses the volume and leaves the target unchanged", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(MatchError(ContainSubstring("refusing to configure additional volume at symlink " + link)))
					Expect(ownership(target, true).Uid).To(Equal(uint32(0)))
				})
			})

			Context("when the symlink's parent is group-writable", func() {
				BeforeEach(func() {
					Expect(os.Chmod(jobsDir, 0775)).To(Succeed())
				})

				It("refuses the volume and leaves the target unchanged", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(MatchError(ContainSubstring("refusing to configure additional volume at symlink " + link)))
					Expect(ownership(target, true).Uid).To(Equal(uint32(0)))
				})
			})

			Context("when the symlink's parent is other-writable", func() {
				BeforeEach(func() {
					Expect(os.Chmod(jobsDir, 0757)).To(Succeed())
				})

				It("refuses the volume and leaves the target unchanged", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(MatchError(ContainSubstring("refusing to configure additional volume at symlink " + link)))
					Expect(ownership(target, true).Uid).To(Equal(uint32(0)))
				})
			})

			Context("when a later link in the chain is not trusted", func() {
				BeforeEach(func() {
					hopDir := filepath.Join(systemRoot, "hop")
					Expect(os.Mkdir(hopDir, 0755)).To(Succeed())
					Expect(os.Chown(hopDir, int(user.UID), int(user.GID))).To(Succeed())
					hop := filepath.Join(hopDir, "observability-store")
					Expect(os.Symlink(target, hop)).To(Succeed())

					Expect(os.Remove(link)).To(Succeed())
					Expect(os.Symlink(hop, link)).To(Succeed())
				})

				It("refuses the volume and leaves the target unchanged", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(MatchError(ContainSubstring("refusing to configure additional volume at symlink " + link)))
					Expect(ownership(target, true).Uid).To(Equal(uint32(0)))
				})
			})

			Context("when an intermediate link in the chain sits in a writable directory", func() {
				BeforeEach(func() {
					hopDir := filepath.Join(systemRoot, "hop")
					Expect(os.Mkdir(hopDir, 0755)).To(Succeed())
					Expect(os.Chmod(hopDir, 0777)).To(Succeed())
					Expect(os.Symlink(filepath.Dir(target), filepath.Join(hopDir, "dir"))).To(Succeed())

					Expect(os.Remove(link)).To(Succeed())
					Expect(os.Symlink(filepath.Join(hopDir, "dir", "sha"), link)).To(Succeed())
				})

				It("refuses the volume and leaves the target unchanged", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(MatchError(ContainSubstring("refusing to configure additional volume")))
					Expect(ownership(target, true).Uid).To(Equal(uint32(0)))
				})
			})
		})

		Context("when a volume should be mounted only", func() {
			BeforeEach(func() {
				procCfg.AdditionalVolumes = append(procCfg.AdditionalVolumes, config.Volume{
					Path:      filepath.Join(systemRoot, "mount", "only"),
					MountOnly: true,
				})
			})

			It("does not create that directory", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				for _, vol := range procCfg.AdditionalVolumes {
					if vol.MountOnly {
						Expect(vol.Path).NotTo(BeADirectory())
					}
				}
			})
		})

		Context("when a volume should be shared", func() {
			var sharedPath string

			BeforeEach(func() {
				sharedPath = filepath.Join(systemRoot, "share", "me")
				Expect(os.MkdirAll(sharedPath, 0755)).To(Succeed())
				procCfg.AdditionalVolumes = append(procCfg.AdditionalVolumes, config.Volume{
					Path:   sharedPath,
					Shared: true,
				})
			})

			It("passes a descriptor for the volume to the mount sharer", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				info, err := os.Stat(sharedPath)
				Expect(err).NotTo(HaveOccurred())
				Expect(mountSharer.sharedMounts).To(ConsistOf(sharedPath))
				Expect(mountSharer.pinnedVolumes).To(HaveLen(1))
				Expect(os.SameFile(info, mountSharer.pinnedVolumes[0])).To(BeTrue())
			})

			It("locks the volume while it's creating it and making it shared", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				Expect(volumeLocker.lockedPaths).To(ConsistOf(sharedPath))
			})

			Context("when the mount sharing fails", func() {
				BeforeEach(func() {
					mountSharer.err = errors.New("disaster")
				})

				It("returns an error", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(HaveOccurred())
				})
			})

			Context("when the locking fails", func() {
				BeforeEach(func() {
					volumeLocker.err = errors.New("disaster")
				})

				It("returns an error", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(HaveOccurred())
				})
			})

			Context("when an intermediate component is an untrusted symlink", func() {
				BeforeEach(func() {
					writable := filepath.Join(systemRoot, "writable")
					Expect(os.Mkdir(writable, 0775)).To(Succeed())
					Expect(os.Chmod(writable, 0775)).To(Succeed())
					link := filepath.Join(writable, "link")
					Expect(os.Symlink("missing", link)).To(Succeed())
					procCfg.AdditionalVolumes[len(procCfg.AdditionalVolumes)-1].Path = filepath.Join(link, "volume")
				})

				It("rejects the path before calling the mount sharer", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(MatchError(ContainSubstring("refusing to share symlink")))
					Expect(mountSharer.sharedMounts).To(BeEmpty())
				})
			})

			Context("when the volume is also declared as mount only", func() {
				BeforeEach(func() {
					procCfg.AdditionalVolumes[len(procCfg.AdditionalVolumes)-1].MountOnly = true
				})

				It("still shares the mount point", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())

					Expect(mountSharer.sharedMounts).To(ConsistOf(sharedPath))
					Expect(mountSharer.pinnedVolumes).To(BeEmpty())
				})
			})
		})

		Context("when the user requests a persistent disk", func() {
			BeforeEach(func() {
				procCfg.PersistentDisk = true
			})

			It("creates the job prerequisites", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				// Store Directory
				storeDirInfo, err := os.Stat(bpmCfg.StoreDir().External())
				Expect(err).NotTo(HaveOccurred())
				Expect(storeDirInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
				Expect(storeDirInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(200)))
				Expect(storeDirInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(300)))
			})

			Context("and the persistent disk directory does not exist", func() {
				BeforeEach(func() {
					Expect(os.RemoveAll(filepath.Join(systemRoot, "store"))).To(Succeed())
				})

				It("creates the job prerequisites", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(HaveOccurred())
				})
			})
		})

		Context("when the log path is a symlink to a non-existent target", func() {
			var sentinel string

			BeforeEach(func() {
				logDir := bpmCfg.LogDir().External()
				Expect(os.MkdirAll(logDir, 0700)).To(Succeed())

				sentinel = filepath.Join(systemRoot, "sentinel.target")
				Expect(os.Symlink(sentinel, bpmCfg.Stdout().External())).To(Succeed())
			})

			It("refuses to follow the symlink and does not create the target", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).To(HaveOccurred())

				Expect(sentinel).NotTo(BeAnExistingFile())
			})
		})

		Context("when the log path is a symlink to an existing file", func() {
			var sentinel string

			BeforeEach(func() {
				// We must create the log dir first so we can plant a symlink inside it.
				// CreateJobPrerequisites will just chown it.
				logDir := bpmCfg.LogDir().External()
				Expect(os.MkdirAll(logDir, 0700)).To(Succeed())

				sentinel = filepath.Join(systemRoot, "sentinel.target")
				Expect(os.WriteFile(sentinel, []byte("untouched"), 0600)).To(Succeed())

				// Plant a symlink at the stdout log path pointing to the sentinel.
				Expect(os.Symlink(sentinel, bpmCfg.Stdout().External())).To(Succeed())
			})

			It("refuses to follow the symlink and does not modify the target", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).To(HaveOccurred())

				contents, readErr := os.ReadFile(sentinel)
				Expect(readErr).NotTo(HaveOccurred())
				Expect(string(contents)).To(Equal("untouched"))
			})
		})

		Context("when a job directory is a symlink to an existing directory", func() {
			var sentinelDir string

			BeforeEach(func() {
				sentinelDir = filepath.Join(systemRoot, "sentinel-dir")
				Expect(os.MkdirAll(sentinelDir, 0755)).To(Succeed())

				// Plant a symlink at the temp directory pointing to sentinel
				tempDirParent := filepath.Dir(bpmCfg.TempDir().External())
				Expect(os.MkdirAll(tempDirParent, 0700)).To(Succeed())
				Expect(os.Symlink(sentinelDir, bpmCfg.TempDir().External())).To(Succeed())
			})

			It("refuses to follow the symlink and does not alter the target", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("refusing to create directory through symlink"))

				info, statErr := os.Lstat(sentinelDir)
				Expect(statErr).NotTo(HaveOccurred())
				Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0755)))
			})
		})

		// CreateJobPrerequisites runs as root on the host.
		// Several of the paths it chowns live in directories that are bind-mounted
		// writable into the container and owned by vcap, so a compromised container
		// can pre-plant a symlink and redirect root's chown onto an arbitrary host
		// file — a container escape. These tests reproduce the escape against the
		// real entry point and assert the host target's ownership is never changed.
		//
		// The escape is only observable when the chown can actually change an owner,
		// which requires root; the whole suite already runs as root in CI (other
		// cases assert Uid == 200). We skip explicitly when not root so a rootless
		// run reports "skipped" rather than a misleading pass.
		Describe("SECURITY: symlink-following chown (TNZGOV-18900)", func() {
			var hostTarget, hostSentinel string

			// vcapWritableDir creates a directory that models one the
			// container user can write to: owned by vcap
			vcapWritableDir := func() string {
				dir := filepath.Join(systemRoot, "vcap-writable")
				Expect(os.MkdirAll(dir, 0770)).To(Succeed())
				Expect(os.Chmod(dir, 0770)).To(Succeed())
				Expect(os.Chown(dir, int(user.UID), int(user.GID))).To(Succeed())
				return dir
			}

			ownerUID := func(path string) uint32 {
				info, err := os.Stat(path)
				Expect(err).NotTo(HaveOccurred())
				return info.Sys().(*syscall.Stat_t).Uid
			}

			BeforeEach(func() {
				if os.Getuid() != 0 {
					Skip("must run as root to observe the ownership change that constitutes the escape")
				}

				// Stand-in for a sensitive host location (e.g. /etc) that lives
				// OUTSIDE the job tree and is owned by root.
				hostTarget = filepath.Join(systemRoot, "host-sensitive")
				Expect(os.MkdirAll(hostTarget, 0700)).To(Succeed())
				hostSentinel = filepath.Join(hostTarget, "shadow")
				Expect(os.WriteFile(hostSentinel, []byte("root:!locked:"), 0600)).To(Succeed())

				Expect(ownerUID(hostTarget)).To(Equal(uint32(0)))
			})

			Context("when the attacker plants a symlink at a created job directory (leaf)", func() {
				BeforeEach(func() {
					// vcap owns the job data dir inside the container, so it can
					// replace TempDir with a symlink to the host target.
					tempDirParent := filepath.Dir(bpmCfg.TempDir().External())
					Expect(os.MkdirAll(tempDirParent, 0700)).To(Succeed())
					Expect(os.Symlink(hostTarget, bpmCfg.TempDir().External())).To(Succeed())
				})

				It("refuses to follow it and does not chown the host target to vcap", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(ownerUID(hostTarget)).To(Equal(uint32(0)), "host target was chowned to vcap — CONTAINER ESCAPE")
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("refusing to create directory through symlink"))

					contents, readErr := os.ReadFile(hostSentinel)
					Expect(readErr).NotTo(HaveOccurred())
					Expect(string(contents)).To(Equal("root:!locked:"))
				})
			})

			Context("when the attacker plants a symlink at an additional volume (leaf)", func() {
				BeforeEach(func() {
					volParent := vcapWritableDir()
					volPath := filepath.Join(volParent, "vol")
					Expect(os.Symlink(hostTarget, volPath)).To(Succeed())

					procCfg.AdditionalVolumes = append(procCfg.AdditionalVolumes, config.Volume{Path: volPath})
				})

				It("refuses to configure it and does not chown the host target to vcap", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(ownerUID(hostTarget)).To(Equal(uint32(0)), "host target was chowned to vcap — CONTAINER ESCAPE")
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("refusing to configure additional volume at symlink"))

				})
			})

			Context("when the attacker plants a symlink at an intermediate component of an additional volume", func() {
				BeforeEach(func() {
					// A nested volume path below a vcap-writable directory. The
					// attacker controls an intermediate component, not the leaf —
					// the case a leaf-only guard misses.
					volParent := vcapWritableDir()
					Expect(os.Symlink(hostTarget, filepath.Join(volParent, "sub"))).To(Succeed())
					Expect(os.Mkdir(filepath.Join(hostTarget, "leaf"), 0755)).To(Succeed())

					procCfg.AdditionalVolumes = append(procCfg.AdditionalVolumes, config.Volume{
						Path: filepath.Join(volParent, "sub", "leaf"),
					})
				})

				It("refuses to follow the intermediate symlink and does not alter the target", func() {
					_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("refusing to configure additional volume through symlink"))

					Expect(ownerUID(hostTarget)).To(Equal(uint32(0)), "host target was chowned to vcap — CONTAINER ESCAPE")
					leafInfo, statErr := os.Lstat(filepath.Join(hostTarget, "leaf"))
					Expect(statErr).NotTo(HaveOccurred())
					Expect(leafInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0755)))
					if os.Getuid() == 0 {
						Expect(leafInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(0)))
					}
				})
			})
		})

		Context("when the user requests an ephemeral disk", func() {
			BeforeEach(func() {
				procCfg.EphemeralDisk = true
			})

			It("creates the data directory with the correct permissions", func() {
				_, _, err := runcAdapter.CreateJobPrerequisites(bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				// Data Directory
				dataDirInfo, err := os.Stat(bpmCfg.DataDir().External())
				Expect(err).NotTo(HaveOccurred())
				Expect(dataDirInfo.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
				Expect(dataDirInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(200)))
				Expect(dataDirInfo.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(300)))
			})
		})
	})

	Describe("BuildSpec", func() {
		BeforeEach(func() {
			procCfg = &config.ProcessConfig{
				Executable: "/var/vcap/packages/example/bin/example",
				Args: []string{
					"foo",
					"bar",
				},
				Env: map[string]string{
					"RAVE": "true",
					"ONE":  "two",
				},
				EphemeralDisk:  true,
				PersistentDisk: false,
				AdditionalVolumes: []config.Volume{
					{Path: "/path/to/volume/1", Writable: true},
					{Path: "/path/to/volume/jna-tmp", Writable: true, AllowExecutions: true},
					// Duplicate volumes
					{Path: "/path/to/volume/2"},
					{Path: "/path/to/volume/2"},
					// Duplicate data mount
					{Path: bpmCfg.DataDir().Internal()},
					// Testing store mount override
					{Path: bpmCfg.StoreDir().Internal(), Writable: true, AllowExecutions: true},
				},
				Capabilities: []string{"TAIN", "SAICIN"},
			}
		})

		convertEnv := func(env map[string]string) []string {
			var environ []string

			for k, v := range env {
				environ = append(environ, fmt.Sprintf("%s=%s", k, v))
			}

			return environ
		}

		It("converts a bpm config into a runc spec", func() {
			spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
			Expect(err).NotTo(HaveOccurred())

			Expect(spec.Version).To(Equal(specs.Version))

			expectedProcessArgs := append([]string{
				"/var/vcap/packages/bpm/bin/tini",
				"-w",
				"-s",
				"--",
				procCfg.Executable,
			}, procCfg.Args...)

			expectedEnv := convertEnv(procCfg.Env)
			expectedEnv = append(expectedEnv, fmt.Sprintf("TMPDIR=%s", "/var/vcap/data/example/tmp"))
			expectedEnv = append(expectedEnv, fmt.Sprintf("LANG=%s", defaultLang))
			expectedEnv = append(expectedEnv, fmt.Sprintf("PATH=%s", defaultPath(bpmCfg)))
			expectedEnv = append(expectedEnv, fmt.Sprintf("HOME=%s", "/var/vcap/data/example"))

			Expect(spec.Process.Terminal).To(Equal(false))
			Expect(spec.Process.ConsoleSize).To(BeNil())
			Expect(spec.Process.User).To(Equal(user))
			Expect(spec.Process.Args).To(Equal(expectedProcessArgs))
			Expect(spec.Process.Env).To(ConsistOf(expectedEnv))
			Expect(spec.Process.Cwd).To(Equal(filepath.Join("/var/vcap/jobs", jobName)))
			Expect(spec.Process.Rlimits).To(BeNil())
			Expect(spec.Process.NoNewPrivileges).To(Equal(true))
			Expect(spec.Process.Capabilities).To(Equal(&specs.LinuxCapabilities{
				Bounding:    []string{"CAP_TAIN", "CAP_SAICIN"},
				Effective:   nil,
				Inheritable: []string{"CAP_TAIN", "CAP_SAICIN"},
				Permitted:   []string{"CAP_TAIN", "CAP_SAICIN"},
				Ambient:     []string{"CAP_TAIN", "CAP_SAICIN"},
			}))

			Expect(spec.Root).To(Equal(&specs.Root{
				Path: bpmCfg.RootFSPath(),
			}))

			expectedMounts := 24
			if _, err := os.Stat("/lib64"); err != nil {
				expectedMounts--
			}
			Expect(spec.Mounts).To(HaveLen(expectedMounts), fmt.Sprintf("spec.Mounts is actually length %d", len(spec.Mounts)))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/proc",
				Type:        "proc",
				Source:      "proc",
				Options:     nil,
			}))
			Expect(spec.Mounts).To(ContainElement(specs.Mount{
				Destination: "/dev",
				Type:        "tmpfs",
				Source:      "tmpfs",
				Options:     []string{"nosuid", "noexec", "mode=755"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/dev/pts",
				Type:        "devpts",
				Source:      "devpts",
				Options:     []string{"nosuid", "noexec", "newinstance", "ptmxmode=0666", "mode=0620", "gid=5"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/dev/shm",
				Type:        "tmpfs",
				Source:      "shm",
				Options:     []string{"nosuid", "noexec", "nodev", "mode=1777"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/dev/mqueue",
				Type:        "mqueue",
				Source:      "mqueue",
				Options:     []string{"nosuid", "noexec", "nodev"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/sys",
				Type:        "sysfs",
				Source:      "sysfs",
				Options:     []string{"nosuid", "noexec", "nodev", "ro"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/bin",
				Type:        "bind",
				Source:      "/bin",
				Options:     []string{"bind", "nodev", "exec", "nosuid", "ro"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/etc",
				Type:        "bind",
				Source:      "/etc",
				Options:     []string{"bind", "nodev", "exec", "nosuid", "ro"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/usr",
				Type:        "bind",
				Source:      "/usr",
				Options:     []string{"nosuid", "nodev", "exec", "bind", "ro"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/lib",
				Type:        "bind",
				Source:      "/lib",
				Options:     []string{"nosuid", "nodev", "exec", "bind", "ro"},
			}))
			lib64 := specs.Mount{
				Destination: "/lib64",
				Type:        "bind",
				Source:      "/lib64",
				Options:     []string{"nosuid", "nodev", "exec", "bind", "ro"},
			}
			if _, err := os.Stat("/lib64"); err == nil {
				Expect(spec.Mounts).To(HaveMount(lib64))
			} else {
				Expect(spec.Mounts).NotTo(HaveMount(lib64))
			}
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/sbin",
				Type:        "bind",
				Source:      "/sbin",
				Options:     []string{"nosuid", "nodev", "exec", "bind", "ro"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/var/vcap/data/packages",
				Type:        "bind",
				Source:      filepath.Join(systemRoot, "data", "packages"),
				Options:     []string{"nodev", "nosuid", "exec", "bind", "ro"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: filepath.Join("/var/vcap/jobs", jobName),
				Type:        "bind",
				Source:      filepath.Join(systemRoot, "jobs", jobName),
				Options:     []string{"nodev", "nosuid", "exec", "bind", "ro"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/var/vcap/packages",
				Type:        "bind",
				Source:      filepath.Join(systemRoot, "packages"),
				Options:     []string{"nodev", "nosuid", "exec", "bind", "ro"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: filepath.Join("/var/vcap/sys/log", jobName),
				Type:        "bind",
				Source:      filepath.Join(systemRoot, "sys", "log", jobName),
				Options:     []string{"nodev", "nosuid", "noexec", "rbind", "rw"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/path/to/volume/1",
				Type:        "bind",
				Source:      "/path/to/volume/1",
				Options:     []string{"nodev", "nosuid", "noexec", "rbind", "rw"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/path/to/volume/jna-tmp",
				Type:        "bind",
				Source:      "/path/to/volume/jna-tmp",
				Options:     []string{"nodev", "nosuid", "exec", "rbind", "rw"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/path/to/volume/2",
				Type:        "bind",
				Source:      "/path/to/volume/2",
				Options:     []string{"nodev", "nosuid", "noexec", "rbind", "ro"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: filepath.Join("/var/vcap/data", jobName, "tmp"),
				Type:        "bind",
				Source:      filepath.Join(systemRoot, "data", "example", "tmp"),
				Options:     []string{"nodev", "nosuid", "noexec", "rbind", "rw"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/var/tmp",
				Type:        "bind",
				Source:      filepath.Join(systemRoot, "data", "example", "tmp"),
				Options:     []string{"nodev", "nosuid", "noexec", "rbind", "rw"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: "/tmp",
				Type:        "bind",
				Source:      filepath.Join(systemRoot, "data", "example", "tmp"),
				Options:     []string{"nodev", "nosuid", "noexec", "rbind", "rw"},
			}))
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: filepath.Join("/var/vcap/data", jobName),
				Type:        "bind",
				Source:      filepath.Join(systemRoot, "data", "example"),
				Options:     []string{"nodev", "nosuid", "noexec", "rbind", "rw"},
			}))

			// Specified with volume
			Expect(spec.Mounts).To(HaveMount(specs.Mount{
				Destination: filepath.Join("/var/vcap/store", "example"),
				Type:        "bind",
				Source:      filepath.Join("/var/vcap/store", "example"),
				Options:     []string{"nodev", "nosuid", "exec", "rbind", "rw"},
			}))

			// The mounts provided in the default spec are always first and not
			// necessarily sorted.  See specbuilder.DefaultSpec for more information
			nonDefaultMounts := spec.Mounts[5:]
			Expect(sort.SliceIsSorted(nonDefaultMounts, func(i, j int) bool {
				iElems := strings.Split(nonDefaultMounts[i].Destination, "/")
				jElems := strings.Split(nonDefaultMounts[j].Destination, "/")
				return len(iElems) < len(jElems)
			})).To(BeTrue())

			Expect(spec.Linux.RootfsPropagation).To(Equal("private"))
			Expect(spec.Linux.MaskedPaths).To(ConsistOf([]string{
				"/etc/sv",
				"/proc/kcore",
				"/proc/latency_stats",
				"/proc/timer_list",
				"/proc/timer_stats",
				"/proc/sched_debug",
				"/sys/firmware",
			}))

			Expect(spec.Linux.ReadonlyPaths).To(ConsistOf([]string{
				"/proc/asound",
				"/proc/bus",
				"/proc/fs",
				"/proc/irq",
				"/proc/sys",
				"/proc/sysrq-trigger",
			}))

			Expect(spec.Linux.Namespaces).To(ConsistOf(
				specs.LinuxNamespace{Type: "ipc"},
				specs.LinuxNamespace{Type: "mount"},
				specs.LinuxNamespace{Type: "pid"},
				specs.LinuxNamespace{Type: "uts"},
			))

			// This must be part of the existing It block to prevent test pollution
			By("the presence of /run/resolvconf on the host")

			Expect(os.MkdirAll(resolvConfDir, 0700)).To(Succeed())
			Expect(os.MkdirAll(systemdResolvedConfDir, 0700)).To(Succeed())

			specWithResolvConf, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
			Expect(err).NotTo(HaveOccurred())

			Expect(specWithResolvConf.Mounts).To(HaveMount(specs.Mount{
				Destination: resolvConfDir,
				Type:        "bind",
				Source:      resolvConfDir,
				Options:     []string{"nosuid", "nodev", "bind", "ro", "noexec"},
			}))
			Expect(err).NotTo(HaveOccurred())

			Expect(specWithResolvConf.Mounts).To(HaveMount(specs.Mount{
				Destination: systemdResolvedConfDir,
				Type:        "bind",
				Source:      systemdResolvedConfDir,
				Options:     []string{"nosuid", "nodev", "bind", "ro", "noexec"},
			}))

			Expect(os.RemoveAll(resolvConfDir)).To(Succeed())
			Expect(os.RemoveAll(systemdResolvedConfDir)).To(Succeed())
		})

		Context("when a user provides TMPDIR, LANG and PATH, and HOME environment variables", func() {
			BeforeEach(func() {
				procCfg.Env["TMPDIR"] = "/I/AM/A/TMPDIR"
				procCfg.Env["LANG"] = "esperanto"
				procCfg.Env["PATH"] = "some-path"
				procCfg.Env["HOME"] = "some-home"
			})

			It("uses the user-provided values", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				Expect(spec.Process.Env).NotTo(ContainElement(fmt.Sprintf("TMPDIR=%s", bpmCfg.TempDir())))
				Expect(spec.Process.Env).NotTo(ContainElement(fmt.Sprintf("LANG=%s", defaultLang)))
				Expect(spec.Process.Env).NotTo(ContainElement(fmt.Sprintf("PATH=%s", defaultPath(bpmCfg))))
				Expect(spec.Process.Env).NotTo(ContainElement(fmt.Sprintf("HOME=%s", bpmCfg.DataDir())))
				Expect(spec.Process.Env).To(ContainElement("TMPDIR=/I/AM/A/TMPDIR"))
				Expect(spec.Process.Env).To(ContainElement("LANG=esperanto"))
				Expect(spec.Process.Env).To(ContainElement("PATH=some-path"))
				Expect(spec.Process.Env).To(ContainElement("HOME=some-home"))
			})
		})

		Context("when a workdir is provided", func() {
			BeforeEach(func() {
				procCfg.WorkDir = "/I/AM/A/WORKDIR"
			})

			It("sets the current working directory of the process", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				Expect(spec.Process.Cwd).To(Equal("/I/AM/A/WORKDIR"))
			})
		})

		Context("when the user requests a persistent disk", func() {
			BeforeEach(func() {
				procCfg.PersistentDisk = true
			})

			It("bind mounts the store directory into the container", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				Expect(spec.Mounts).To(HaveMount(specs.Mount{
					Destination: filepath.Join("/var/vcap/store", jobName),
					Type:        "bind",
					Source:      filepath.Join(systemRoot, "store", "example"),
					Options:     []string{"nodev", "nosuid", "noexec", "rbind", "rw"},
				}))
			})
		})

		Context("when the user requests an ephemeral disk", func() {
			BeforeEach(func() {
				procCfg.EphemeralDisk = true
			})

			It("bind mounts the data directory into the container", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				Expect(spec.Mounts).To(HaveMount(specs.Mount{
					Destination: filepath.Join("/var/vcap/data", jobName),
					Type:        "bind",
					Source:      filepath.Join(systemRoot, "data", jobName),
					Options:     []string{"nodev", "nosuid", "noexec", "rbind", "rw"},
				}))
			})
		})

		Context("when BPM_PACKAGE_DIR is set", func() {
			BeforeEach(func() {
				originalPackageDir, packageDirSet := os.LookupEnv("BPM_PACKAGE_DIR")
				Expect(os.Setenv("BPM_PACKAGE_DIR", "/usr/libexec/bpm")).To(Succeed())
				DeferCleanup(func() {
					if packageDirSet {
						Expect(os.Setenv("BPM_PACKAGE_DIR", originalPackageDir)).To(Succeed())
					} else {
						Expect(os.Unsetenv("BPM_PACKAGE_DIR")).To(Succeed())
					}
				})
			})

			It("wraps the process with tini from BPM_PACKAGE_DIR and leaves mounts identical to unset", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				Expect(os.Unsetenv("BPM_PACKAGE_DIR")).To(Succeed())
				unsetSpec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				Expect(unsetSpec.Process.Args[0]).To(Equal("/var/vcap/packages/bpm/bin/tini"))
				Expect(spec.Process.Args[0]).To(Equal("/usr/libexec/bpm/bin/tini"))
				Expect(spec.Mounts).To(ConsistOf(unsetSpec.Mounts))
			})
		})

		Context("when limits are provided", func() {
			BeforeEach(func() {
				procCfg.Limits = &config.Limits{}
			})

			It("sets no limits by default", func() {
				_, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
			})

			Context("Memory", func() {
				var expectedMemoryLimit string

				BeforeEach(func() {
					expectedMemoryLimit = "100G"
					procCfg.Limits.Memory = &expectedMemoryLimit
				})

				Context("when the system supports swap", func() {
					BeforeEach(func() {
						features.SwapLimitSupported = true
					})

					It("sets the memory limit on the container", func() {
						spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
						Expect(err).NotTo(HaveOccurred())

						expectedMemoryLimitInBytes, err := bytefmt.ToBytes(expectedMemoryLimit)
						Expect(err).NotTo(HaveOccurred())
						signedExpectedMemoryLimitInBytes := int64(expectedMemoryLimitInBytes)
						Expect(spec.Linux.Resources.Memory).To(Equal(&specs.LinuxMemory{
							Limit: &signedExpectedMemoryLimitInBytes,
							Swap:  &signedExpectedMemoryLimitInBytes,
						}))
					})
				})

				Context("when the system does not support swap", func() {
					BeforeEach(func() {
						features.SwapLimitSupported = false
					})

					It("sets the memory (but not swap) limit on the container", func() {
						spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
						Expect(err).NotTo(HaveOccurred())

						expectedMemoryLimitInBytes, err := bytefmt.ToBytes(expectedMemoryLimit)
						Expect(err).NotTo(HaveOccurred())
						signedExpectedMemoryLimitInBytes := int64(expectedMemoryLimitInBytes)
						Expect(spec.Linux.Resources.Memory).To(Equal(&specs.LinuxMemory{
							Limit: &signedExpectedMemoryLimitInBytes,
						}))
					})
				})

				Context("when the memory limit is invalid", func() {
					BeforeEach(func() {
						memoryLimit := "invalid byte value"
						procCfg.Limits.Memory = &memoryLimit
					})

					It("returns an error", func() {
						_, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
						Expect(err).To(HaveOccurred())
					})
				})
			})

			Context("OpenFiles", func() {
				var expectedOpenFilesLimit uint64

				BeforeEach(func() {
					expectedOpenFilesLimit = 2444
					procCfg.Limits.OpenFiles = &expectedOpenFilesLimit
				})

				It("sets the rlimit on the process", func() {
					spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())

					Expect(spec.Process.Rlimits).To(ConsistOf([]specs.POSIXRlimit{
						{
							Type: "RLIMIT_NOFILE",
							Hard: expectedOpenFilesLimit,
							Soft: expectedOpenFilesLimit,
						},
					}))
				})
			})

			Context("CoreFileSize", func() {
				var expectedCoreFileSize uint64

				BeforeEach(func() {
					expectedCoreFileSize = 4096
					procCfg.Limits.CoreFileSize = &expectedCoreFileSize
				})

				It("sets the rlimit on the process", func() {
					spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())

					Expect(spec.Process.Rlimits).To(ConsistOf([]specs.POSIXRlimit{
						{
							Type: "RLIMIT_CORE",
							Hard: expectedCoreFileSize,
							Soft: expectedCoreFileSize,
						},
					}))
				})
			})

			Context("Pids", func() {
				var pidLimit int64

				BeforeEach(func() {
					pidLimit = int64(30)
					procCfg.Limits.Processes = &pidLimit
				})

				It("sets a PidLimit on the container", func() {
					spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())

					Expect(spec.Linux).NotTo(BeNil())
					Expect(spec.Linux.Resources).NotTo(BeNil())
					Expect(spec.Linux.Resources.Pids).NotTo(BeNil())
					Expect(*spec.Linux.Resources.Pids).To(Equal(specs.LinuxPids{
						Limit: &pidLimit,
					}))
				})
			})
		})

		Context("when the limits configuration is not provided", func() {
			BeforeEach(func() {
				procCfg.Limits = nil
			})

			It("does not set a memory limit", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				Expect(spec.Linux.Resources.Memory).To(BeNil())
			})
		})

		Context("when seccomp is not supported", func() {
			BeforeEach(func() {
				features.SeccompSupported = false
				identityGlob := func(pattern string) ([]string, error) {
					return []string{pattern}, nil
				}
				runcAdapter = NewRuncAdapter(features, identityGlob, mountSharer.MakeShared, volumeLocker, cgroupsPathForFn)
			})

			It("disables seccomp in the spec", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				Expect(spec.Linux.Seccomp).To(BeNil())
			})

			It("does not affect other security features", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				// User should still be the unprivileged user
				Expect(spec.Process.User).To(Equal(user))

				// NoNewPrivileges should still be true
				Expect(spec.Process.NoNewPrivileges).To(BeTrue())

				// Masked and readonly paths should still be set
				Expect(spec.Linux.MaskedPaths).NotTo(BeEmpty())
				Expect(spec.Linux.ReadonlyPaths).NotTo(BeEmpty())

				// Capabilities should still be limited
				Expect(spec.Process.Capabilities.Bounding).To(Equal([]string{"CAP_TAIN", "CAP_SAICIN"}))

				// Mounts should still have nosuid
				var hasMountWithNosuid bool
				for _, mount := range spec.Mounts {
					for _, opt := range mount.Options {
						if opt == "nosuid" {
							hasMountWithNosuid = true
							break
						}
					}
				}
				Expect(hasMountWithNosuid).To(BeTrue())
			})

			Context("when privileged mode is also enabled", func() {
				BeforeEach(func() {
					procCfg.Unsafe = &config.Unsafe{Privileged: true}
				})

				It("privileged mode takes precedence", func() {
					spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())

					// Seccomp should still be nil
					Expect(spec.Linux.Seccomp).To(BeNil())

					// But other privileged settings should apply
					Expect(spec.Process.User).To(Equal(specs.User{UID: 0, GID: 0}))
					Expect(spec.Process.NoNewPrivileges).To(BeFalse())
					Expect(spec.Linux.MaskedPaths).To(Equal([]string{}))
					Expect(spec.Linux.ReadonlyPaths).To(Equal([]string{}))
				})
			})
		})

		Context("when seccomp is supported", func() {
			BeforeEach(func() {
				features.SeccompSupported = true
				identityGlob := func(pattern string) ([]string, error) {
					return []string{pattern}, nil
				}
				runcAdapter = NewRuncAdapter(features, identityGlob, mountSharer.MakeShared, volumeLocker, cgroupsPathForFn)
			})

			It("includes seccomp in the spec", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				Expect(spec.Linux.Seccomp).NotTo(BeNil())
				Expect(spec.Linux.Seccomp.Architectures).NotTo(BeEmpty())
				Expect(spec.Linux.Seccomp.Syscalls).NotTo(BeEmpty())
			})
		})

		Context("when the user requests a privileged container", func() {
			BeforeEach(func() {
				procCfg.Unsafe = &config.Unsafe{Privileged: true}
			})

			It("uses the root user", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				Expect(spec.Process.User).To(Equal(specs.User{UID: 0, GID: 0}))
			})

			It("does not restrict new privileges", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				Expect(spec.Process.NoNewPrivileges).To(BeFalse())
			})

			It("does not set seccomp", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				Expect(spec.Linux.Seccomp).To(BeNil())
			})

			It("does not restrict /proc and /sys", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				Expect(spec.Linux.MaskedPaths).To(Equal([]string{}))
				Expect(spec.Linux.ReadonlyPaths).To(Equal([]string{}))
			})

			It("does not restrict capabilities", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				expectedCapabilities := append(
					[]string{"CAP_TAIN", "CAP_SAICIN"},
					specbuilder.DefaultPrivilegedCapabilities()...,
				)
				Expect(spec.Process.Capabilities).To(Equal(&specs.LinuxCapabilities{
					Ambient:     expectedCapabilities,
					Bounding:    expectedCapabilities,
					Effective:   nil,
					Inheritable: expectedCapabilities,
					Permitted:   expectedCapabilities,
				}))
			})

			It("removes the nosuid option from all mounts", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())
				for _, mount := range spec.Mounts {
					Expect(mount.Options).NotTo(ContainElement("nosuid"))
				}
			})
		})

		Context("when the user requests unrestricted volumes", func() {
			BeforeEach(func() {
				procCfg.Unsafe = &config.Unsafe{
					UnrestrictedVolumes: []config.Volume{
						{Path: "/this/is/an/unrestricted/path"},
						{Path: "/writable/executable/path", Writable: true, AllowExecutions: true},
						{Path: "/var/vcap/jobs/example/config/config.yml", MountOnly: true},
						{Path: "/var/vcap/jobs/other/config/config.yml", MountOnly: true, AllowExecutions: true},
						{Path: "/var/vcap/jobs/example-two/config/config.yml", MountOnly: true, AllowExecutions: true},
					},
				}
			})

			It("adds the volumes to the list of mounts", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				Expect(spec.Mounts).To(HaveMount(specs.Mount{
					Destination: "/this/is/an/unrestricted/path",
					Type:        "bind",
					Source:      "/this/is/an/unrestricted/path",
					Options:     []string{"nodev", "nosuid", "noexec", "rbind", "ro"},
				}))
				Expect(spec.Mounts).To(HaveMount(specs.Mount{
					Destination: "/writable/executable/path",
					Type:        "bind",
					Source:      "/writable/executable/path",
					Options:     []string{"nodev", "nosuid", "exec", "rbind", "rw"},
				}))
				Expect(spec.Mounts).To(HaveMount(specs.Mount{
					Destination: "/var/vcap/jobs/other/config/config.yml",
					Type:        "bind",
					Source:      "/var/vcap/jobs/other/config/config.yml",
					Options:     []string{"nodev", "nosuid", "rbind", "exec", "ro"},
				}))
				Expect(spec.Mounts).To(HaveMount(specs.Mount{
					Destination: "/var/vcap/jobs/example-two/config/config.yml",
					Type:        "bind",
					Source:      "/var/vcap/jobs/example-two/config/config.yml",
					Options:     []string{"nodev", "nosuid", "rbind", "exec", "ro"},
				}))
			})

			It("does not add the volume if it is a subdirectory of a bosh mount for this job", func() {
				spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
				Expect(err).NotTo(HaveOccurred())

				Expect(spec.Mounts).NotTo(HaveMount(specs.Mount{
					Destination: "/var/vcap/jobs/example/config/config.yml",
					Type:        "bind",
					Source:      "/var/vcap/jobs/example/config/config.yml",
					Options:     []string{"nodev", "nosuid", "noexec", "rbind", "ro"},
				}))
			})

			Context("when the user requests a glob", func() {
				BeforeEach(func() {
					procCfg.Unsafe = &config.Unsafe{
						UnrestrictedVolumes: []config.Volume{
							{Path: "/*/file.txt", Writable: true, AllowExecutions: true},
							{Path: "/var/vcap/jobs/*/config/config.yml", MountOnly: true},
						},
					}
				})

				JustBeforeEach(func() {
					fakeGlob := func(pattern string) ([]string, error) {
						switch pattern {
						case "/*/file.txt":
							return []string{
								"/unrestricted/file.txt",
								"/other/file.txt",
							}, nil
						case "/var/vcap/jobs/*/config/config.yml":
							return []string{
								"/var/vcap/jobs/example/config/config.yml",
								"/var/vcap/jobs/other-job/config/config.yml",
							}, nil
						default:
							return []string{pattern}, nil
						}
					}
					runcAdapter = NewRuncAdapter(features, fakeGlob, mountSharer.MakeShared, volumeLocker, cgroupsPathForFn)
				})

				It("adds volumes for whatever the volume matches", func() {
					spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())

					Expect(spec.Mounts).To(HaveMount(specs.Mount{
						Destination: "/unrestricted/file.txt",
						Type:        "bind",
						Source:      "/unrestricted/file.txt",
						Options:     []string{"nodev", "nosuid", "exec", "rbind", "rw"},
					}))
					Expect(spec.Mounts).To(HaveMount(specs.Mount{
						Destination: "/other/file.txt",
						Type:        "bind",
						Source:      "/other/file.txt",
						Options:     []string{"nodev", "nosuid", "exec", "rbind", "rw"},
					}))
					Expect(spec.Mounts).To(HaveMount(specs.Mount{
						Destination: "/var/vcap/jobs/other-job/config/config.yml",
						Type:        "bind",
						Source:      "/var/vcap/jobs/other-job/config/config.yml",
						Options:     []string{"nodev", "nosuid", "noexec", "rbind", "ro"},
					}))
				})

				It("does not add the volume if the glob is a subdirectory of a bosh mount for this job", func() {
					spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())

					Expect(spec.Mounts).NotTo(HaveMount(specs.Mount{
						Destination: "/var/vcap/jobs/example/config/config.yml",
						Type:        "bind",
						Source:      "/var/vcap/jobs/example/config/config.yml",
						Options:     []string{"nodev", "nosuid", "noexec", "rbind", "ro"},
					}))
				})

				Context("when the glob fails", func() {
					JustBeforeEach(func() {
						fail := func(path string) ([]string, error) {
							return nil, errors.New("doomed from the start")
						}
						runcAdapter = NewRuncAdapter(features, fail, mountSharer.MakeShared, volumeLocker, cgroupsPathForFn)
					})

					It("returns an error", func() {
						_, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
						Expect(err).To(HaveOccurred())
					})
				})
			})
		})

		Context("cgroup path scoping", func() {
			Context("when cgroupsPathForFn returns a path", func() {
				BeforeEach(func() {
					cgroupsPathForFn = func(containerID string) (string, error) {
						return "/scoped/" + containerID, nil
					}
				})

				It("sets CgroupsPath to the returned value", func() {
					spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())
					Expect(spec.Linux.CgroupsPath).To(Equal("/scoped/" + bpmCfg.ContainerID()))
				})
			})

			Context("when cgroupsPathForFn returns an error", func() {
				BeforeEach(func() {
					cgroupsPathForFn = func(containerID string) (string, error) {
						return "", fmt.Errorf("not on cgroup v2")
					}
				})

				It("leaves CgroupsPath empty", func() {
					spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())
					Expect(spec.Linux.CgroupsPath).To(BeEmpty())
				})
			})

			Context("when cgroupsPathForFn is nil", func() {
				BeforeEach(func() {
					cgroupsPathForFn = nil
				})

				It("leaves CgroupsPath empty", func() {
					spec, err := runcAdapter.BuildSpec(logger, bpmCfg, procCfg, user)
					Expect(err).NotTo(HaveOccurred())
					Expect(spec.Linux.CgroupsPath).To(BeEmpty())
				})
			})
		})
	})
})

// HaveMount is a convenience matcher which combines ContainElement and BeMount
// into a single matcher.
func HaveMount(expected specs.Mount) types.GomegaMatcher {
	return ContainElement(BeMount(expected))
}

// BeMount is a Gomega matcher which checks if two mounts are the same. Mounts
// are considered equivalent if their destination, source, type are the same as
// well as the set of options being the same (order independent).
func BeMount(expected specs.Mount) types.GomegaMatcher {
	return &beMountMatcher{
		expected: expected,
	}
}

type beMountMatcher struct {
	expected specs.Mount
}

func (matcher *beMountMatcher) Match(actual interface{}) (bool, error) {
	actualMount, ok := actual.(specs.Mount)
	if !ok {
		return false, fmt.Errorf("expected argument to be a Mount but it was a %T", actual)
	}

	if success, err := Equal(matcher.expected.Destination).Match(actualMount.Destination); !success {
		return success, err
	}

	if success, err := Equal(matcher.expected.Source).Match(actualMount.Source); !success {
		return success, err
	}

	if success, err := Equal(matcher.expected.Type).Match(actualMount.Type); !success {
		return success, err
	}

	if success, err := ConsistOf(matcher.expected.Options).Match(actualMount.Options); !success {
		return success, err
	}

	return true, nil
}

func (matcher *beMountMatcher) FailureMessage(actual interface{}) (message string) {
	return fmt.Sprintf("Expected\n\t%#v\nto be the same mount as\n\t%#v", actual, matcher.expected)
}

func (matcher *beMountMatcher) NegatedFailureMessage(actual interface{}) (message string) {
	return fmt.Sprintf("Expected\n\t%#v\nnot to be the same mount as\n\t%#v", actual, matcher.expected)
}

type fakeLock struct{}

func (l *fakeLock) Unlock() error {
	return nil
}

type fakeVolumeLocker struct {
	lockedPaths []string
	err         error
}

func (l *fakeVolumeLocker) LockVolume(path string) (hostlock.LockedLock, error) {
	if l.err != nil {
		return nil, l.err
	}
	l.lockedPaths = append(l.lockedPaths, path)
	return &fakeLock{}, nil
}

type fakeMountSharer struct {
	sharedMounts  []string
	pinnedVolumes []os.FileInfo
	err           error
}

func (ms *fakeMountSharer) MakeShared(path string, volume *os.File) error {
	if ms.err != nil {
		return ms.err
	}
	if volume != nil {
		info, err := volume.Stat()
		if err != nil {
			return err
		}
		ms.pinnedVolumes = append(ms.pinnedVolumes, info)
	}
	ms.sharedMounts = append(ms.sharedMounts, path)
	return nil
}
