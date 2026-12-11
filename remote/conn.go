// Copyright 2026 The ggwd Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build (unix && !ios && !android) || windows

package remote

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Conn is one end of the protocol over a unix socket, which Windows has too since Windows 10
// 1803. Send may be called from several goroutines at once; Receive from one.
type Conn struct {
	c *net.UnixConn

	version atomic.Uint32
	sendM   sync.Mutex

	buf []byte // received and not yet decoded
	fds []int  // files received and not yet given to a SharedMemory (unix systems)
}

// NewConn returns the protocol's end of c, speaking [Version] by default.
func NewConn(c *net.UnixConn) *Conn {
	conn := &Conn{c: c}
	conn.version.Store(uint32(Version))
	return conn
}

// SetVersion sets the negotiated protocol version used to encode and decode messages on c.
func (c *Conn) SetVersion(v uint16) {
	if v == 0 {
		v = Version
	}
	c.version.Store(uint32(v))
}

// Version returns the protocol version configured on c.
func (c *Conn) Version() uint16 {
	return uint16(c.version.Load())
}

// Dial connects to the viewer at path, trying again for DialTimeout while nothing listens there.
func Dial(path string) (*Conn, error) {
	deadline := time.Now().Add(DialTimeout)
	for {
		c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
		if err == nil {
			return NewConn(c), nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Send sends m. A SharedMemory's file goes with it where the system passes files.
func (c *Conn) Send(m Message) error {
	b := EncodeVersion(m, c.Version())
	c.sendM.Lock()
	defer c.sendM.Unlock()
	if sm, ok := m.(*SharedMemory); ok {
		var err error
		if b, err = c.sendSharedMemory(b, sm); err != nil {
			return err
		}
	}
	for len(b) > 0 {
		n, err := c.c.Write(b)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

// Receive returns the next message.
func (c *Conn) Receive() (Message, error) {
	for {
		if len(c.buf) >= 4 {
			n := binary.LittleEndian.Uint32(c.buf)
			if n > MaxFrameSize {
				return nil, fmt.Errorf("remote: a frame of %d bytes", n)
			}
			if len(c.buf) >= 4+int(n) {
				m, err := DecodeVersion(c.buf[4:4+n], c.Version())
				c.buf = c.buf[4+n:]
				if err != nil {
					return nil, err
				}
				if sm, ok := m.(*SharedMemory); ok {
					if err := c.receivedSharedMemory(sm); err != nil {
						return nil, err
					}
				}
				return m, nil
			}
		}
		if err := c.read(); err != nil {
			return nil, err
		}
	}
}

func (c *Conn) read() error {
	var b [64 << 10]byte
	n, err := c.readMsg(b[:])
	if err != nil {
		return err
	}
	// Compact what is left of the buffer before it grows.
	if len(c.buf) == 0 {
		c.buf = c.buf[:0:0]
	}
	c.buf = append(c.buf, b[:n]...)
	if n == 0 {
		return errors.New("remote: the connection closed")
	}
	return nil
}

// Close closes the connection, and the files received that no message took.
func (c *Conn) Close() error {
	c.closeFiles()
	return c.c.Close()
}
