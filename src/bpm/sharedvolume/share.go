// @AI-Generated
// Modified with AI assistance

// Copyright (C) 2019-Present CloudFoundry.org Foundation, Inc. All rights reserved.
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

package sharedvolume

import (
	"errors"
	"fmt"
	"os"

	"github.com/moby/sys/mountinfo"
	"golang.org/x/sys/unix"
)

// MakeShared turns a volume into a shared mountpoint. Mount-only volumes pass
// nil and are shared by path. An open volume is shared through its descriptor.
func MakeShared(path string, volume *os.File) error {
	if volume == nil {
		return makeSharedPath(path)
	}
	return makeSharedFile(volume)
}

// makeSharedPath takes a path and turns it into a shared mountpoint. Due to the
// requirement of only being able to share an existing mountpoint this function
// will also bind mount a path to itself if it is not already a mountpoint. In
// the case of an error in making the mountpoint shared this identity mount
// will be rolled back.
func makeSharedPath(path string) error {
	isMount, err := mountinfo.Mounted(path)
	if err != nil {
		return err
	}

	if !isMount {
		if err := unix.Mount(path, path, "", unix.MS_BIND, ""); err != nil {
			return err
		}
	}

	// These options were taken from tracing the execution of `mount
	// --make-shared`.
	if err := unix.Mount("none", path, "", unix.MS_SHARED, ""); err != nil {
		if !isMount {
			_ = unix.Unmount(path, 0) //nolint:errcheck
			return err
		}
	}

	return nil
}

// makeSharedFile operates on the pinned volume and never looks up its name.
func makeSharedFile(volume *os.File) error {
	fd := int(volume.Fd())
	shared := unix.MountAttr{Propagation: unix.MS_SHARED}

	err := unix.MountSetattr(fd, "", unix.AT_EMPTY_PATH, &shared)
	if err == nil {
		return nil
	}
	// Propagation can only be changed at a mount root. For an ordinary file or
	// directory, prepare a detached bind mount before attaching it to the volume.
	if !errors.Is(err, unix.EINVAL) {
		return fmt.Errorf("share mount %s: %w", volume.Name(), err)
	}

	mount, err := unix.OpenTree(fd, "", unix.AT_EMPTY_PATH|unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC)
	if err != nil {
		return fmt.Errorf("clone mount for %s: %w", volume.Name(), err)
	}
	defer func() { _ = unix.Close(mount) }() //nolint:errcheck

	if err := unix.MountSetattr(mount, "", unix.AT_EMPTY_PATH, &shared); err != nil {
		return fmt.Errorf("share detached mount for %s: %w", volume.Name(), err)
	}
	if err := unix.MoveMount(mount, "", fd, "", unix.MOVE_MOUNT_F_EMPTY_PATH|unix.MOVE_MOUNT_T_EMPTY_PATH); err != nil {
		return fmt.Errorf("attach shared mount for %s: %w", volume.Name(), err)
	}
	return nil
}
