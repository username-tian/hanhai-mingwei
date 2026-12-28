//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package handler

import (
	"mime"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/common"
)

// TestTenantInviteEmailHeadersAreASCII: the invitation subject carries the
// Chinese brand, so Subject and From must be RFC 2047 encoded-words; every
// header byte stays ASCII.
func TestTenantInviteEmailHeadersAreASCII(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	portNumber, _ := strconv.Atoi(port)

	received := make(chan string, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		text := textproto.NewConn(conn)
		defer text.Close()
		_ = text.PrintfLine("220 mock-smtp ready")
		for {
			line, readErr := text.ReadLine()
			if readErr != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"):
				_ = text.PrintfLine("250 mock-smtp")
			case strings.HasPrefix(line, "MAIL FROM:"), strings.HasPrefix(line, "RCPT TO:"):
				_ = text.PrintfLine("250 ok")
			case line == "DATA":
				_ = text.PrintfLine("354 go ahead")
				body, bodyErr := textproto.NewReader(text.R).ReadDotBytes()
				if bodyErr != nil {
					return
				}
				received <- string(body)
				_ = text.PrintfLine("250 ok")
			case line == "QUIT":
				_ = text.PrintfLine("221 bye")
				return
			}
		}
	}()

	err = sendTenantInviteEmail(common.SMTPConfig{
		MailServer:      "127.0.0.1",
		MailPort:        portNumber,
		MailFromAddress: "noreply@example.com",
		MailFromName:    "瀚海明微",
		MailFrontendURL: "https://hanhai-mingwei.io",
	}, "invitee@example.com", "invitee@example.com", "tenant-1", "alice")
	if err != nil {
		t.Fatalf("sendTenantInviteEmail: %v", err)
	}

	select {
	case message := <-received:
		headers, _, ok := strings.Cut(strings.ReplaceAll(message, "\r\n", "\n"), "\n\n")
		if !ok {
			t.Fatalf("no header block in message: %q", message)
		}
		for i := 0; i < len(headers); i++ {
			if b := headers[i]; b > 0x7e {
				t.Fatalf("header byte 0x%02x is not ASCII: %q", b, headers)
			}
		}
		want := map[string]string{"Subject": "瀚海明微 Invitation", "From": "瀚海明微 <noreply@example.com>"}
		for _, line := range strings.Split(headers, "\n") {
			name, value, _ := strings.Cut(line, ": ")
			if _, ok := want[name]; !ok {
				continue
			}
			decoded, decodeErr := (&mime.WordDecoder{}).DecodeHeader(value)
			if decodeErr != nil {
				t.Fatalf("DecodeHeader(%q): %v", value, decodeErr)
			}
			if decoded != want[name] {
				t.Errorf("%s = %q (decoded %q), want %q", name, value, decoded, want[name])
			}
			delete(want, name)
		}
		for name := range want {
			t.Errorf("%s header missing from %q", name, headers)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("mock SMTP server received no message")
	}
}
