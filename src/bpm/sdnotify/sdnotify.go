// Copyright (C) 2018-Present CloudFoundry.org Foundation, Inc. All rights reserved.
//
// This program and the accompanying materials are made available under
// the terms of the under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package sdnotify sends notification datagrams to $NOTIFY_SOCKET.

package sdnotify

import (
	"net"
	"os"
)

// Notify sends state (e.g. "READY=1") to the socket named by $NOTIFY_SOCKET.
// It reports false, nil when the variable is unset.
func Notify(state string) (bool, error) {
	path := os.Getenv("NOTIFY_SOCKET")
	if path == "" {
		return false, nil
	}
	if path[0] == '@' { // abstract socket
		path = "\x00" + path[1:]
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		return false, err
	}
	defer conn.Close() //nolint:errcheck

	if _, err := conn.Write([]byte(state)); err != nil {
		return false, err
	}
	return true, nil
}
