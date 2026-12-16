// Copyright (C) 2018-Present CloudFoundry.org Foundation, Inc. All rights reserved.
//
// This program and the accompanying materials are made available under
// the terms of the under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package sdnotify_test

import (
	"net"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"bpm/sdnotify"
)

var _ = Describe("sdnotify", func() {
	It("sends a datagram to NOTIFY_SOCKET", func() {
		sock := filepath.Join(GinkgoT().TempDir(), "notify")
		conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sock, Net: "unixgram"})
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { Expect(conn.Close()).To(Succeed()) })
		GinkgoT().Setenv("NOTIFY_SOCKET", sock)

		sent, err := sdnotify.Notify("READY=1\nSTATUS=ready")
		Expect(err).NotTo(HaveOccurred())
		Expect(sent).To(BeTrue())

		buf := make([]byte, 128)
		Expect(conn.SetReadDeadline(time.Now().Add(2 * time.Second))).To(Succeed())
		n, _, err := conn.ReadFromUnix(buf)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(buf[:n])).To(Equal("READY=1\nSTATUS=ready"))
	})

	It("does nothing when NOTIFY_SOCKET is unset", func() {
		GinkgoT().Setenv("NOTIFY_SOCKET", "")
		sent, err := sdnotify.Notify("READY=1")
		Expect(err).NotTo(HaveOccurred())
		Expect(sent).To(BeFalse())
	})
})
