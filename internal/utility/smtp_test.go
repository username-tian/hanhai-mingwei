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

package utility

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

// resetCodeEmailHeaders sends one reset-code email to a loopback SMTP server
// and returns the header block the server received.
func resetCodeEmailHeaders(t *testing.T, cfg common.SMTPConfig) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	cfg.MailServer = "127.0.0.1"
	cfg.MailPort, _ = strconv.Atoi(port)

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

	if err = SendResetCodeEmail(cfg, "user@example.com", "123456", 10); err != nil {
		t.Fatalf("SendResetCodeEmail: %v", err)
	}
	select {
	case message := <-received:
		// Accept either CRLF or LF line endings when locating the header block.
		headers, _, _ := strings.Cut(strings.ReplaceAll(message, "\r\n", "\n"), "\n\n")
		return headers
	case <-time.After(10 * time.Second):
		t.Fatal("mock SMTP server received no message")
		return ""
	}
}

// TestResetCodeEmailHeadersAreASCII: the default sender name is the Chinese
// brand, so the From header must carry it as an RFC 2047 encoded-word. Raw
// UTF-8 in a header is not RFC 5322 and is mangled by strict MTAs.
func TestResetCodeEmailHeadersAreASCII(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		fromName string
		wantFrom string
	}{
		{"default brand name", "", "瀚海明微 <noreply@example.com>"},
		// net/mail quotes an ASCII display name, which is also valid RFC 5322.
		{"configured ASCII name", "Support", `"Support" <noreply@example.com>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			headers := resetCodeEmailHeaders(t, common.SMTPConfig{
				MailFromAddress: "noreply@example.com",
				MailFromName:    tc.fromName,
			})
			for i := 0; i < len(headers); i++ {
				if b := headers[i]; b > 0x7e {
					t.Fatalf("header byte 0x%02x is not ASCII: %q", b, headers)
				}
			}
			var from string
			for _, line := range strings.Split(headers, "\n") {
				if value, ok := strings.CutPrefix(line, "From: "); ok {
					from = value
				}
			}
			decoded, err := (&mime.WordDecoder{}).DecodeHeader(from)
			if err != nil {
				t.Fatalf("DecodeHeader(%q): %v", from, err)
			}
			if decoded != tc.wantFrom {
				t.Errorf("From = %q (decoded %q), want %q", from, decoded, tc.wantFrom)
			}
		})
	}
}
