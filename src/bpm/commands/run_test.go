// Copyright (C) 2018-Present CloudFoundry.org Foundation, Inc. All rights reserved.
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

package commands

import "testing"

func TestLimitedBufferContinuesWritingAfterLimit(t *testing.T) {
	output := newLimitedBuffer(5)
	if n, err := output.Write([]byte("1234")); err != nil || n != 4 {
		t.Fatalf("first Write() = (%d, %v), want (4, nil)", n, err)
	}
	if n, err := output.Write([]byte("56789")); err != nil || n != 5 {
		t.Fatalf("second Write() = (%d, %v), want (5, nil)", n, err)
	}
	if got := output.String(); got != "12345" {
		t.Fatalf("String() = %q, want %q", got, "12345")
	}
	if !output.Truncated() {
		t.Fatal("Truncated() = false, want true")
	}
}
