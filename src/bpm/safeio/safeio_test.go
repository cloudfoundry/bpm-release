// @AI-Generated
// Modified with AI assistance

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

package safeio_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"golang.org/x/sys/unix"

	"bpm/safeio"
)

var _ = Describe("OpenAppendChown", func() {
	var (
		tmpDir   string
		uid, gid int
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "safeio")
		Expect(err).NotTo(HaveOccurred())

		uid = os.Getuid()
		gid = os.Getgid()
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	Context("when the path does not yet exist and the parent is a regular directory", func() {
		It("creates the file with the requested mode and ownership", func() {
			path := filepath.Join(tmpDir, "fresh.log")

			f, err := safeio.OpenAppendChown(path, uid, gid, 0600)
			Expect(err).NotTo(HaveOccurred())
			defer f.Close() //nolint:errcheck

			info, err := f.Stat()
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0600)))
			Expect(info.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(uid)))
			Expect(info.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(gid)))
		})
	})

	Context("when the path already exists as a regular file", func() {
		It("opens the existing file for append without truncating it", func() {
			path := filepath.Join(tmpDir, "existing.log")
			Expect(os.WriteFile(path, []byte("first\n"), 0600)).To(Succeed())

			f, err := safeio.OpenAppendChown(path, uid, gid, 0600)
			Expect(err).NotTo(HaveOccurred())
			defer f.Close() //nolint:errcheck

			_, err = f.WriteString("second\n")
			Expect(err).NotTo(HaveOccurred())

			contents, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(contents)).To(Equal("first\nsecond\n"))
		})
	})

	Context("when the leaf path is a symlink to an existing file", func() {
		var (
			target string
			link   string
		)

		BeforeEach(func() {
			target = filepath.Join(tmpDir, "target.txt")
			link = filepath.Join(tmpDir, "link.log")

			Expect(os.WriteFile(target, []byte("untouched"), 0600)).To(Succeed())
			Expect(os.Symlink(target, link)).To(Succeed())
		})

		It("returns an ELOOP error and does not modify the target", func() {
			_, err := safeio.OpenAppendChown(link, uid, gid, 0600)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, unix.ELOOP)).To(BeTrue(), "expected error to wrap unix.ELOOP, got %v", err)

			contents, err := os.ReadFile(target)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(contents)).To(Equal("untouched"))
		})
	})

	Context("when the leaf path is a symlink to a non-existent target", func() {
		var (
			target string
			link   string
		)

		BeforeEach(func() {
			target = filepath.Join(tmpDir, "missing-target.txt")
			link = filepath.Join(tmpDir, "link.log")

			Expect(os.Symlink(target, link)).To(Succeed())
		})

		It("returns an ELOOP error and does not create the target", func() {
			_, err := safeio.OpenAppendChown(link, uid, gid, 0600)
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, unix.ELOOP)).To(BeTrue(), "expected error to wrap unix.ELOOP, got %v", err)

			Expect(target).NotTo(BeAnExistingFile())
		})
	})

	Context("when the parent directory does not exist", func() {
		It("returns an ENOENT-style error and does not create anything", func() {
			path := filepath.Join(tmpDir, "missing-dir", "file.log")

			_, err := safeio.OpenAppendChown(path, uid, gid, 0600)
			Expect(err).To(HaveOccurred())
			Expect(os.IsNotExist(err)).To(BeTrue(), "expected NotExist error, got %v", err)
			Expect(path).NotTo(BeAnExistingFile())
		})
	})
})

var _ = Describe("MkdirAllChown", func() {
	var (
		tmpDir   string
		uid, gid int
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "safeio-mkdir")
		Expect(err).NotTo(HaveOccurred())

		// MkdirAllChown rejects symlinks in every path component, and on some
		// platforms the temp root itself sits behind one.
		tmpDir, err = filepath.EvalSymlinks(tmpDir)
		Expect(err).NotTo(HaveOccurred())

		uid = os.Getuid()
		gid = os.Getgid()
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	Context("when the directory does not exist", func() {
		It("creates the directory with 0700 permissions and correct ownership", func() {
			dirPath := filepath.Join(tmpDir, "sub", "newdir")

			err := safeio.MkdirAllChown(dirPath, uid, gid)
			Expect(err).NotTo(HaveOccurred())

			info, err := os.Stat(dirPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.IsDir()).To(BeTrue())
			Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
			Expect(info.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(uid)))
			Expect(info.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(gid)))
		})
	})

	Context("when the directory already exists", func() {
		It("ensures ownership without error", func() {
			dirPath := filepath.Join(tmpDir, "existingdir")
			Expect(os.Mkdir(dirPath, 0700)).To(Succeed())

			err := safeio.MkdirAllChown(dirPath, uid, gid)
			Expect(err).NotTo(HaveOccurred())

			info, err := os.Stat(dirPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.IsDir()).To(BeTrue())
		})
	})

	Context("when the path is a symlink to an existing directory", func() {
		var (
			targetDir string
			linkPath  string
		)

		BeforeEach(func() {
			targetDir = filepath.Join(tmpDir, "target-dir")
			linkPath = filepath.Join(tmpDir, "symlink-dir")

			Expect(os.Mkdir(targetDir, 0755)).To(Succeed())
			Expect(os.Symlink(targetDir, linkPath)).To(Succeed())
		})

		It("refuses to follow the symlink and returns an error", func() {
			err := safeio.MkdirAllChown(linkPath, uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to create directory through symlink"))

			// Target directory should retain original permissions
			info, err := os.Lstat(targetDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0755)))
		})
	})

	Context("when the path is a symlink to a non-existent path", func() {
		var (
			targetDir string
			linkPath  string
		)

		BeforeEach(func() {
			targetDir = filepath.Join(tmpDir, "nonexistent-target")
			linkPath = filepath.Join(tmpDir, "dangling-link")

			Expect(os.Symlink(targetDir, linkPath)).To(Succeed())
		})

		It("refuses to follow the symlink and does not create the target", func() {
			err := safeio.MkdirAllChown(linkPath, uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to create directory through symlink"))

			_, err = os.Lstat(targetDir)
			Expect(os.IsNotExist(err)).To(BeTrue())
		})
	})

	Context("when the path exists as a regular file", func() {
		It("returns an error", func() {
			filePath := filepath.Join(tmpDir, "regular-file")
			Expect(os.WriteFile(filePath, []byte("data"), 0600)).To(Succeed())

			err := safeio.MkdirAllChown(filePath, uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("exists and is not a directory"))
		})
	})

	Context("when an intermediate component is a symlink", func() {
		var protectedDir string

		BeforeEach(func() {
			protectedDir = filepath.Join(tmpDir, "protected")
			Expect(os.MkdirAll(protectedDir, 0755)).To(Succeed())

			writable := filepath.Join(tmpDir, "writable")
			Expect(os.MkdirAll(writable, 0777)).To(Succeed())
			Expect(os.Chmod(writable, 0777)).To(Succeed())
			Expect(os.Symlink(protectedDir, filepath.Join(writable, "a"))).To(Succeed())
		})

		It("refuses to follow the symlink and does not create the leaf under the target", func() {
			err := safeio.MkdirAllChown(filepath.Join(tmpDir, "writable", "a", "b"), uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to create directory through symlink"))

			_, statErr := os.Lstat(filepath.Join(protectedDir, "b"))
			Expect(os.IsNotExist(statErr)).To(BeTrue(), "leaf was created through the intermediate symlink")
		})
	})

	Context("when the path is relative", func() {
		It("returns an error", func() {
			err := safeio.MkdirAllChown("relative/path", uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("relative path"))
		})
	})

	Context("when an absolute path contains a parent component", func() {
		It("rejects the path before creating a directory", func() {
			path := tmpDir + "/missing/../newdir"

			err := safeio.MkdirAllChown(path, uid, gid)
			Expect(err).To(MatchError(ContainSubstring("non-canonical path")))
			Expect(filepath.Join(tmpDir, "newdir")).NotTo(BeADirectory())
		})
	})

	Context("when the path is the filesystem root", func() {
		It("returns an error", func() {
			err := safeio.MkdirAllChown("/", uid, gid)
			Expect(err).To(MatchError(ContainSubstring("refusing to create directory at /")))
		})
	})

	// The BOSH root is configurable (bosh.Path), and depending on stemcell and
	// release any of sys, sys/log or sys/run may be a root-owned symlink into
	// /var/vcap/data. These specs model that layout under the temp root rather
	// than touching the real /var/vcap
	Describe("trusted intermediate symlinks", func() {
		BeforeEach(func() {
			if os.Getuid() != 0 {
				Skip("must run as root to control the ownership the trust check keys off")
			}
		})

		It("follows a root-owned symlink in a root-owned, non-writable parent", func() {
			target := filepath.Join(tmpDir, "data", "sys", "log")
			Expect(os.MkdirAll(target, 0755)).To(Succeed())

			sysDir := filepath.Join(tmpDir, "sys")
			Expect(os.MkdirAll(sysDir, 0755)).To(Succeed())
			Expect(os.Symlink(target, filepath.Join(sysDir, "log"))).To(Succeed())

			jobDir := filepath.Join(sysDir, "log", "test-job")
			Expect(safeio.MkdirAllChown(jobDir, uid, gid)).To(Succeed())

			info, err := os.Lstat(filepath.Join(target, "test-job"))
			Expect(err).NotTo(HaveOccurred())
			Expect(info.IsDir()).To(BeTrue())
		})

		It("changes file ownership through a trusted intermediate symlink with Lchown", func() {
			target := filepath.Join(tmpDir, "data", "sys", "log")
			Expect(os.MkdirAll(target, 0755)).To(Succeed())
			filePath := filepath.Join(target, "test.log")
			Expect(os.WriteFile(filePath, []byte("data"), 0600)).To(Succeed())

			sysDir := filepath.Join(tmpDir, "sys")
			Expect(os.MkdirAll(sysDir, 0755)).To(Succeed())
			Expect(os.Symlink(target, filepath.Join(sysDir, "log"))).To(Succeed())

			Expect(safeio.Lchown(filepath.Join(sysDir, "log", "test.log"), 1000, 1000)).To(Succeed())

			info, err := os.Stat(filePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(1000)))
			Expect(info.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(1000)))
		})

		It("changes file mode through a trusted intermediate symlink with Lchmod", func() {
			target := filepath.Join(tmpDir, "data", "sys", "log")
			Expect(os.MkdirAll(target, 0755)).To(Succeed())
			filePath := filepath.Join(target, "test.log")
			Expect(os.WriteFile(filePath, []byte("data"), 0600)).To(Succeed())

			sysDir := filepath.Join(tmpDir, "sys")
			Expect(os.MkdirAll(sysDir, 0755)).To(Succeed())
			Expect(os.Symlink(target, filepath.Join(sysDir, "log"))).To(Succeed())

			Expect(safeio.Lchmod(filepath.Join(sysDir, "log", "test.log"), 0640)).To(Succeed())

			info, err := os.Stat(filePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0640)))
		})

		It("follows a root-owned symlink at the sys component itself", func() {
			target := filepath.Join(tmpDir, "data", "sys")
			Expect(os.MkdirAll(filepath.Join(target, "log"), 0755)).To(Succeed())
			Expect(os.Symlink(target, filepath.Join(tmpDir, "sys"))).To(Succeed())

			jobDir := filepath.Join(tmpDir, "sys", "log", "test-job")
			Expect(safeio.MkdirAllChown(jobDir, uid, gid)).To(Succeed())

			info, err := os.Lstat(filepath.Join(target, "log", "test-job"))
			Expect(err).NotTo(HaveOccurred())
			Expect(info.IsDir()).To(BeTrue())
		})

		It("walks an absolute target with a trusted relative link inside it", func() {
			target := filepath.Join(tmpDir, "data", "log")
			sysDir := filepath.Join(tmpDir, "sys")
			Expect(os.MkdirAll(target, 0755)).To(Succeed())
			Expect(os.Mkdir(sysDir, 0755)).To(Succeed())
			Expect(os.Symlink("../data/log", filepath.Join(sysDir, "log"))).To(Succeed())
			Expect(os.Symlink(filepath.Join(sysDir, "log"), filepath.Join(tmpDir, "alias"))).To(Succeed())

			Expect(safeio.MkdirAllChown(filepath.Join(tmpDir, "alias", "job"), uid, gid)).To(Succeed())
			Expect(filepath.Join(target, "job")).To(BeADirectory())
		})

		It("rejects a nested link in a group-writable directory", func() {
			target := filepath.Join(tmpDir, "target.txt")
			Expect(os.WriteFile(target, []byte("target"), 0640)).To(Succeed())
			before, err := os.Stat(target)
			Expect(err).NotTo(HaveOccurred())
			beforeOwner := before.Sys().(*syscall.Stat_t)

			writable := filepath.Join(tmpDir, "writable")
			Expect(os.Mkdir(writable, 0775)).To(Succeed())
			Expect(os.Chmod(writable, 0775)).To(Succeed())
			nestedLink := filepath.Join(writable, "nested")
			Expect(os.Symlink(target, nestedLink)).To(Succeed())
			alias := filepath.Join(tmpDir, "alias")
			Expect(os.Symlink(nestedLink, alias)).To(Succeed())

			// The regular file cannot act as an intermediate directory. The
			// error must still come from rejecting the nested link.
			err = safeio.MkdirAllChown(filepath.Join(alias, "job"), uid, gid)
			Expect(err).To(MatchError(ContainSubstring("refusing to create directory through symlink")))

			after, err := os.Stat(target)
			Expect(err).NotTo(HaveOccurred())
			afterOwner := after.Sys().(*syscall.Stat_t)
			Expect(afterOwner.Uid).To(Equal(beforeOwner.Uid))
			Expect(afterOwner.Gid).To(Equal(beforeOwner.Gid))
			Expect(after.Mode()).To(Equal(before.Mode()))
		})

		It("returns ELOOP for a cycle of trusted links", func() {
			Expect(os.Symlink("second", filepath.Join(tmpDir, "first"))).To(Succeed())
			Expect(os.Symlink("first", filepath.Join(tmpDir, "second"))).To(Succeed())

			err := safeio.MkdirAllChown(filepath.Join(tmpDir, "first", "job"), uid, gid)
			Expect(errors.Is(err, unix.ELOOP)).To(BeTrue())
		})

		It("refuses a root-owned symlink whose parent is group-writable", func() {
			target := filepath.Join(tmpDir, "host-sensitive")
			Expect(os.MkdirAll(target, 0700)).To(Succeed())

			writable := filepath.Join(tmpDir, "writable")
			Expect(os.MkdirAll(writable, 0775)).To(Succeed())
			Expect(os.Chmod(writable, 0775)).To(Succeed())
			Expect(os.Symlink(target, filepath.Join(writable, "sub"))).To(Succeed())

			err := safeio.MkdirAllChown(filepath.Join(writable, "sub", "job"), uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to create directory through symlink"))

			_, statErr := os.Lstat(filepath.Join(target, "job"))
			Expect(os.IsNotExist(statErr)).To(BeTrue())
		})

		It("follows a non-root symlink in a root-owned, non-writable parent", func() {
			target := filepath.Join(tmpDir, "target")
			Expect(os.MkdirAll(target, 0755)).To(Succeed())

			parent := filepath.Join(tmpDir, "parent")
			Expect(os.MkdirAll(parent, 0755)).To(Succeed())
			link := filepath.Join(parent, "sub")
			Expect(os.Symlink(target, link)).To(Succeed())
			Expect(os.Lchown(link, 1000, 1000)).To(Succeed())

			Expect(safeio.MkdirAllChown(filepath.Join(link, "job"), uid, gid)).To(Succeed())

			info, err := os.Lstat(filepath.Join(target, "job"))
			Expect(err).NotTo(HaveOccurred())
			Expect(info.IsDir()).To(BeTrue())
		})

		It("refuses a symlink in a parent not owned by root", func() {
			target := filepath.Join(tmpDir, "host-sensitive")
			Expect(os.MkdirAll(target, 0700)).To(Succeed())

			parent := filepath.Join(tmpDir, "parent")
			Expect(os.MkdirAll(parent, 0755)).To(Succeed())
			Expect(os.Chown(parent, 1000, 1000)).To(Succeed())
			link := filepath.Join(parent, "sub")
			Expect(os.Symlink(target, link)).To(Succeed())

			err := safeio.MkdirAllChown(filepath.Join(parent, "sub", "job"), uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to create directory through symlink"))

			_, statErr := os.Lstat(filepath.Join(target, "job"))
			Expect(os.IsNotExist(statErr)).To(BeTrue())
		})

		It("refuses a trusted-looking symlink at the leaf", func() {
			target := filepath.Join(tmpDir, "data", "job")
			Expect(os.MkdirAll(target, 0755)).To(Succeed())

			sysDir := filepath.Join(tmpDir, "sys")
			Expect(os.MkdirAll(sysDir, 0755)).To(Succeed())
			Expect(os.Symlink(target, filepath.Join(sysDir, "job"))).To(Succeed())

			err := safeio.MkdirAllChown(filepath.Join(sysDir, "job"), uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to create directory through symlink"))
		})
	})
})

var _ = Describe("Lchown", func() {
	var (
		tmpDir   string
		uid, gid int
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "safeio-lchown")
		Expect(err).NotTo(HaveOccurred())

		tmpDir, err = filepath.EvalSymlinks(tmpDir)
		Expect(err).NotTo(HaveOccurred())

		uid = os.Getuid()
		gid = os.Getgid()
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	Context("when the path is a regular file", func() {
		It("successfully changes ownership", func() {
			filePath := filepath.Join(tmpDir, "file.txt")
			Expect(os.WriteFile(filePath, []byte("test"), 0600)).To(Succeed())

			err := safeio.Lchown(filePath, uid, gid)
			Expect(err).NotTo(HaveOccurred())

			info, err := os.Stat(filePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(uid)))
			Expect(info.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(gid)))
		})
	})

	Context("when the path is a symlink", func() {
		It("refuses to chown and returns an error without altering the target", func() {
			target := filepath.Join(tmpDir, "target.txt")
			link := filepath.Join(tmpDir, "link.txt")

			Expect(os.WriteFile(target, []byte("protected"), 0600)).To(Succeed())
			Expect(os.Symlink(target, link)).To(Succeed())

			err := safeio.Lchown(link, uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to chown symlink"))
		})
	})

	Context("when an intermediate component is a symlink", func() {
		It("refuses to chown without altering the target", func() {
			protectedDir := filepath.Join(tmpDir, "protected")
			Expect(os.MkdirAll(protectedDir, 0755)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(protectedDir, "target.txt"), []byte("data"), 0600)).To(Succeed())

			writable := filepath.Join(tmpDir, "writable")
			Expect(os.MkdirAll(writable, 0777)).To(Succeed())
			Expect(os.Chmod(writable, 0777)).To(Succeed())
			Expect(os.Symlink(protectedDir, filepath.Join(writable, "sub"))).To(Succeed())

			err := safeio.Lchown(filepath.Join(writable, "sub", "target.txt"), uid, gid)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to chown symlink"))
		})
	})

	Context("when the path is the filesystem root", func() {
		It("returns an error", func() {
			err := safeio.Lchown("/", uid, gid)
			Expect(err).To(MatchError(ContainSubstring("refusing to chown at /")))
		})
	})
})

var _ = Describe("Lchmod", func() {
	var (
		tmpDir string
	)

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "safeio-lchmod")
		Expect(err).NotTo(HaveOccurred())

		tmpDir, err = filepath.EvalSymlinks(tmpDir)
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	Context("when the path is a directory", func() {
		It("changes permissions successfully", func() {
			dirPath := filepath.Join(tmpDir, "testdir")
			Expect(os.Mkdir(dirPath, 0755)).To(Succeed())

			err := safeio.Lchmod(dirPath, 0700)
			Expect(err).NotTo(HaveOccurred())

			info, err := os.Stat(dirPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
		})
	})

	Context("when the path is a regular file", func() {
		It("changes permissions successfully", func() {
			filePath := filepath.Join(tmpDir, "file.txt")
			Expect(os.WriteFile(filePath, []byte("test"), 0644)).To(Succeed())

			err := safeio.Lchmod(filePath, 0600)
			Expect(err).NotTo(HaveOccurred())

			info, err := os.Stat(filePath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0600)))
		})
	})

	Context("when the path is a FIFO", func() {
		It("changes permissions without blocking", func() {
			fifoPath := filepath.Join(tmpDir, "test.fifo")
			Expect(unix.Mkfifo(fifoPath, 0644)).To(Succeed())

			done := make(chan error, 1)
			go func() {
				done <- safeio.Lchmod(fifoPath, 0600)
			}()

			var err error
			select {
			case err = <-done:
				Expect(err).NotTo(HaveOccurred())
			case <-time.After(2 * time.Second):
				Fail("safeio.Lchmod blocked on opening FIFO")
			}

			info, err := os.Stat(fifoPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0600)))
		})
	})

	Context("when the path is a symlink", func() {
		It("refuses to chmod and returns an error without altering the target", func() {
			targetDir := filepath.Join(tmpDir, "target")
			Expect(os.Mkdir(targetDir, 0755)).To(Succeed())
			link := filepath.Join(tmpDir, "link")
			Expect(os.Symlink(targetDir, link)).To(Succeed())

			err := safeio.Lchmod(link, 0700)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to chmod symlink"))

			info, err := os.Stat(targetDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0755)))
		})
	})

	Context("when an intermediate component is a symlink", func() {
		It("refuses to chmod without altering the target", func() {
			protectedDir := filepath.Join(tmpDir, "protected")
			Expect(os.MkdirAll(protectedDir, 0755)).To(Succeed())

			writable := filepath.Join(tmpDir, "writable")
			Expect(os.MkdirAll(writable, 0777)).To(Succeed())
			Expect(os.Chmod(writable, 0777)).To(Succeed())
			Expect(os.Symlink(protectedDir, filepath.Join(writable, "sub"))).To(Succeed())

			err := safeio.Lchmod(filepath.Join(writable, "sub", "testdir"), 0700)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("refusing to chmod symlink"))

			info, err := os.Stat(protectedDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0755)))
		})
	})

	Context("when the path is the filesystem root", func() {
		It("returns an error", func() {
			err := safeio.Lchmod("/", 0700)
			Expect(err).To(MatchError(ContainSubstring("refusing to chmod at /")))
		})
	})
})

var _ = Describe("OpenVolume", func() {
	var tmpDir string

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "safeio-volume")
		Expect(err).NotTo(HaveOccurred())

		tmpDir, err = filepath.EvalSymlinks(tmpDir)
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	sameFile := func(f *os.File, path string) bool {
		pinned, err := f.Stat()
		Expect(err).NotTo(HaveOccurred())
		want, err := os.Stat(path)
		Expect(err).NotTo(HaveOccurred())
		return os.SameFile(pinned, want)
	}

	It("pins an existing directory", func() {
		dir := filepath.Join(tmpDir, "vol")
		Expect(os.Mkdir(dir, 0755)).To(Succeed())

		f, err := safeio.OpenVolume(dir, "share")
		Expect(err).NotTo(HaveOccurred())
		defer f.Close() //nolint:errcheck
		Expect(sameFile(f, dir)).To(BeTrue())
	})

	It("reports a missing volume as not existing", func() {
		_, err := safeio.OpenVolume(filepath.Join(tmpDir, "missing", "vol"), "share")
		Expect(errors.Is(err, os.ErrNotExist)).To(BeTrue())
	})

	Context("when the leaf is a symlink", func() {
		var jobsDir, target, link string

		BeforeEach(func() {
			if os.Getuid() != 0 {
				Skip("must run as root to control the ownership the trust check keys off")
			}

			target = filepath.Join(tmpDir, "data", "jobs", "job", "sha")
			Expect(os.MkdirAll(target, 0755)).To(Succeed())

			jobsDir = filepath.Join(tmpDir, "jobs")
			Expect(os.Mkdir(jobsDir, 0755)).To(Succeed())
			link = filepath.Join(jobsDir, "job")
			Expect(os.Symlink(target, link)).To(Succeed())
		})

		It("pins the target of a root-owned symlink in a root-owned 0755 parent", func() {
			f, err := safeio.OpenVolume(link, "share")
			Expect(err).NotTo(HaveOccurred())
			defer f.Close() //nolint:errcheck
			Expect(sameFile(f, target)).To(BeTrue())
		})

		It("pins the target of a trusted relative symlink to a regular file", func() {
			file := filepath.Join(target, "file")
			Expect(os.WriteFile(file, []byte("data"), 0600)).To(Succeed())
			fileLink := filepath.Join(jobsDir, "file")
			Expect(os.Symlink("../data/jobs/job/sha/file", fileLink)).To(Succeed())

			f, err := safeio.OpenVolume(fileLink, "share")
			Expect(err).NotTo(HaveOccurred())
			defer f.Close() //nolint:errcheck
			Expect(sameFile(f, file)).To(BeTrue())
		})

		It("pins the target of a non-root symlink in a root-owned 0755 parent", func() {
			Expect(os.Lchown(link, 1000, 1000)).To(Succeed())

			f, err := safeio.OpenVolume(link, "share")
			Expect(err).NotTo(HaveOccurred())
			defer f.Close() //nolint:errcheck
			Expect(sameFile(f, target)).To(BeTrue())
		})

		It("pins a directory below a non-root intermediate symlink in a root-owned 0755 parent", func() {
			sub := filepath.Join(target, "tmp")
			Expect(os.Mkdir(sub, 0755)).To(Succeed())
			Expect(os.Lchown(link, 1000, 1000)).To(Succeed())

			f, err := safeio.OpenVolume(filepath.Join(link, "tmp"), "share")
			Expect(err).NotTo(HaveOccurred())
			defer f.Close() //nolint:errcheck
			Expect(sameFile(f, sub)).To(BeTrue())
		})

		for _, owner := range []int{0, 1000} {
			It(fmt.Sprintf("refuses a symlink owned by uid %d in a parent not owned by root", owner), func() {
				Expect(os.Chown(jobsDir, 1000, 1000)).To(Succeed())
				Expect(os.Lchown(link, owner, owner)).To(Succeed())

				_, err := safeio.OpenVolume(link, "share")
				Expect(err).To(MatchError(ContainSubstring("refusing to share symlink at " + link)))
				var leafErr *safeio.LeafSymlinkError
				Expect(errors.As(err, &leafErr)).To(BeTrue())
			})
		}

		It("refuses a symlink in a sticky, world-writable parent", func() {
			Expect(os.Chmod(jobsDir, 01777)).To(Succeed())

			_, err := safeio.OpenVolume(link, "share")
			Expect(err).To(MatchError(ContainSubstring("refusing to share symlink at " + link)))
		})

		It("refuses a root-owned symlink in a group-writable parent", func() {
			Expect(os.Chmod(jobsDir, 0775)).To(Succeed())

			_, err := safeio.OpenVolume(link, "share")
			Expect(err).To(MatchError(ContainSubstring("refusing to share symlink at " + link)))
		})

		It("refuses a root-owned symlink in an other-writable parent", func() {
			Expect(os.Chmod(jobsDir, 0757)).To(Succeed())

			_, err := safeio.OpenVolume(link, "share")
			Expect(err).To(MatchError(ContainSubstring("refusing to share symlink at " + link)))
		})

		It("refuses a chain whose final link sits in a parent not owned by root", func() {
			hopDir := filepath.Join(tmpDir, "hop")
			Expect(os.Mkdir(hopDir, 0755)).To(Succeed())
			Expect(os.Chown(hopDir, 1000, 1000)).To(Succeed())
			hop := filepath.Join(hopDir, "job")
			Expect(os.Symlink(target, hop)).To(Succeed())

			chained := filepath.Join(jobsDir, "chained")
			Expect(os.Symlink(hop, chained)).To(Succeed())

			_, err := safeio.OpenVolume(chained, "share")
			Expect(err).To(MatchError(ContainSubstring("refusing to share symlink")))
		})

		It("refuses a chain whose intermediate link sits in a writable parent", func() {
			hopDir := filepath.Join(tmpDir, "hop")
			Expect(os.Mkdir(hopDir, 0755)).To(Succeed())
			Expect(os.Chmod(hopDir, 0777)).To(Succeed())
			Expect(os.Symlink(filepath.Dir(target), filepath.Join(hopDir, "dir"))).To(Succeed())

			chained := filepath.Join(jobsDir, "chained")
			Expect(os.Symlink(filepath.Join(hopDir, "dir", "sha"), chained)).To(Succeed())

			_, err := safeio.OpenVolume(chained, "share")
			Expect(err).To(MatchError(ContainSubstring("refusing to share symlink")))
		})

		It("pins the target of a chain where every link is trusted", func() {
			hopDir := filepath.Join(tmpDir, "hop")
			Expect(os.Mkdir(hopDir, 0755)).To(Succeed())
			hop := filepath.Join(hopDir, "job")
			Expect(os.Symlink(target, hop)).To(Succeed())

			chained := filepath.Join(jobsDir, "chained")
			Expect(os.Symlink(hop, chained)).To(Succeed())

			f, err := safeio.OpenVolume(chained, "share")
			Expect(err).NotTo(HaveOccurred())
			defer f.Close() //nolint:errcheck
			Expect(sameFile(f, target)).To(BeTrue())
		})

		It("refuses a symlink loop", func() {
			loop := filepath.Join(jobsDir, "loop")
			Expect(os.Symlink(loop, loop)).To(Succeed())

			_, err := safeio.OpenVolume(loop, "share")
			Expect(errors.Is(err, unix.ELOOP)).To(BeTrue())
		})
	})
})

var _ = Describe("SecureVolume", func() {
	var tmpDir string

	BeforeEach(func() {
		if os.Getuid() != 0 {
			Skip("must run as root to change ownership")
		}

		var err error
		tmpDir, err = os.MkdirTemp("", "safeio-secure")
		Expect(err).NotTo(HaveOccurred())

		tmpDir, err = filepath.EvalSymlinks(tmpDir)
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		Expect(os.RemoveAll(tmpDir)).To(Succeed())
	})

	It("chowns a pinned symlink target directory and sets mode 0700 without touching the link", func() {
		target := filepath.Join(tmpDir, "data", "job")
		Expect(os.MkdirAll(target, 0755)).To(Succeed())
		jobsDir := filepath.Join(tmpDir, "jobs")
		Expect(os.Mkdir(jobsDir, 0755)).To(Succeed())
		link := filepath.Join(jobsDir, "job")
		Expect(os.Symlink(target, link)).To(Succeed())

		f, err := safeio.OpenVolume(link, "share")
		Expect(err).NotTo(HaveOccurred())
		defer f.Close() //nolint:errcheck

		Expect(safeio.SecureVolume(f, 1000, 1001)).To(Succeed())

		info, err := os.Stat(target)
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0700)))
		Expect(info.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(1000)))
		Expect(info.Sys().(*syscall.Stat_t).Gid).To(Equal(uint32(1001)))

		linkInfo, err := os.Lstat(link)
		Expect(err).NotTo(HaveOccurred())
		Expect(linkInfo.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(0)))
	})

	It("chowns a pinned regular file without changing its mode", func() {
		file := filepath.Join(tmpDir, "file")
		Expect(os.WriteFile(file, []byte("data"), 0640)).To(Succeed())

		f, err := safeio.OpenVolume(file, "share")
		Expect(err).NotTo(HaveOccurred())
		defer f.Close() //nolint:errcheck

		Expect(safeio.SecureVolume(f, 1000, 1001)).To(Succeed())

		info, err := os.Stat(file)
		Expect(err).NotTo(HaveOccurred())
		Expect(info.Mode() & os.ModePerm).To(Equal(os.FileMode(0640)))
		Expect(info.Sys().(*syscall.Stat_t).Uid).To(Equal(uint32(1000)))
	})
})
