// Copyright 2023 Google Inc. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE.uuid file.
//
// newID and nextV7Time are adapted from google/uuid v1.6.0 version7.go,
// trimmed to string generation with crypto/rand and a process-local
// monotonic sequence. They do not replace model-supplied correlation IDs,
// message sequences, or CAS versions.

package agent

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

var (
	idMu       sync.Mutex
	lastV7Time int64
)

func newID() string {
	var value [16]byte
	_, _ = rand.Read(value[:])
	idMu.Lock()
	timestamp := nextV7Time(time.Now().UnixNano(), lastV7Time)
	lastV7Time = timestamp
	idMu.Unlock()
	milli, seq := timestamp>>12, timestamp&0xfff
	value[0] = byte(milli >> 40)
	value[1] = byte(milli >> 32)
	value[2] = byte(milli >> 24)
	value[3] = byte(milli >> 16)
	value[4] = byte(milli >> 8)
	value[5] = byte(milli)
	value[6] = 0x70 | byte(seq>>8)
	value[7] = byte(seq)
	value[8] = 0x80 | (value[8] & 0x3f)
	var out [36]byte
	hex.Encode(out[0:8], value[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], value[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], value[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], value[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], value[10:16])
	return string(out[:])
}

func nextV7Time(nano, previous int64) int64 {
	const nanoPerMilli = 1000000
	milli := nano / nanoPerMilli
	seq := (nano - milli*nanoPerMilli) >> 8
	next := milli<<12 + seq
	if next <= previous {
		next = previous + 1
	}
	return next
}
