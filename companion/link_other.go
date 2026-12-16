//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"net"
	"time"
)

// Development stand-in for the named pipe: the same line protocol on TCP 127.0.0.1:18095.
func runGameLink() {
	ln, err := net.Listen("tcp", "127.0.0.1:18095")
	if err != nil {
		logf("game link: %v", err)
		return
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			continue
		}
		for len(cmdCh) > 0 {
			<-cmdCh
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			sc := bufio.NewScanner(conn)
			sc.Buffer(make([]byte, 1<<20), 8<<20)
			for sc.Scan() {
				queueGameLine(bytes.Clone(sc.Bytes()))
			}
		}()
	loop:
		for {
			select {
			case <-done:
				break loop
			case c := <-cmdCh:
				conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
				if _, err := conn.Write([]byte(c + "\n")); err != nil {
					break loop
				}
			}
		}
		conn.Close()
		onGameDisconnected()
	}
}

func singleInstance() bool       { return true }
func waitForProcessExit(pid int) { select {} }
