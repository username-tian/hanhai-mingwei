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

package gateway

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/server"
	"hanhai-mingwei/internal/server/bootstrap"
	"hanhai-mingwei/internal/server/config"
)

func TestParseArgs(t *testing.T) {
	args, err := ParseArgs([]string{"hanhai-mingwei-gateway"})
	if err != nil {
		t.Fatalf("ParseArgs: %v", err)
	}
	if args.Mode == nil || *args.Mode != "gateway" {
		t.Errorf("mode = %v, want gateway", args.Mode)
	}
	if args.ConfigPath == nil || *args.ConfigPath != "" || args.LogLevel != nil || args.Port != nil {
		t.Errorf("omitted flags left values behind: %+v", args)
	}

	args, err = ParseArgs([]string{"hanhai-mingwei-gateway", "--config", "local.yaml", "--log-level", "debug", "--port", "9446"})
	if err != nil {
		t.Fatalf("ParseArgs with flags: %v", err)
	}
	if *args.ConfigPath != "local.yaml" || *args.LogLevel != "debug" || *args.Port != 9446 {
		t.Errorf("the flags were not kept: %+v", args)
	}

	// -h, -v and their long forms answer before the flags are validated.
	for _, flag := range []string{"-h", "--help"} {
		args, err = ParseArgs([]string{"hanhai-mingwei-gateway", flag, "--port", "0"})
		if err != nil || !*args.HelpFlag || *args.VersionFlag {
			t.Errorf("%s = (%+v, %v), want the help flag and no error", flag, args, err)
		}
	}
	for _, flag := range []string{"-v", "--version"} {
		args, err = ParseArgs([]string{"hanhai-mingwei-gateway", flag})
		if err != nil || *args.HelpFlag || !*args.VersionFlag {
			t.Errorf("%s = (%+v, %v), want the version flag and no error", flag, args, err)
		}
	}

	for _, flags := range [][]string{
		{"--port", "0"}, {"--port", "70000"}, {"--log-level", "verbose"}, {"--unknown"},
	} {
		if _, err = ParseArgs(append([]string{"hanhai-mingwei-gateway"}, flags...)); err == nil {
			t.Errorf("ParseArgs accepted %v, want an error", flags)
		}
	}
}

// configure loads a configuration with the given gateway section and keeps
// the environment out of it.
func configure(t *testing.T, gatewaySection string) {
	t.Helper()
	for _, name := range []string{"HOST", "PORT", "URL", "TOKEN"} {
		t.Setenv("HANHAI_MINGWEI_GATEWAY_"+name, "")
	}
	path := filepath.Join(t.TempDir(), "service_conf.yaml")
	if err := os.WriteFile(path, []byte(gatewaySection+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := server.Init(path); err != nil {
		t.Fatalf("read the configuration: %v", err)
	}
	shared.Store("")
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find a free port: %v", err)
	}
	_, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	_ = listener.Close()
	return port
}

func TestUseGatewayMakesUpASecretForTheGatewayInsideThisProcess(t *testing.T) {
	port := freePort(t)
	configure(t, fmt.Sprintf("gateway:\n  host: 127.0.0.1\n  port: %d\n", port))
	if err := UseGateway(); err != nil {
		t.Fatalf("UseGateway: %v", err)
	}
	token := GatewayToken()
	if len(token) < 32 {
		t.Fatalf("the made-up secret is %d characters long, want a long one", len(token))
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	listening := make(chan struct{}, 1)
	served := make(chan error, 1)
	go func() {
		served <- Run(ctx, common.ServerTypeStandalone, "gateway", &bootstrap.ServerArgs{Ready: func() error {
			listening <- struct{}{}
			return nil
		}})
	}()
	select {
	case <-listening:
	case err := <-served:
		t.Fatalf("the gateway stopped before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway never started listening")
	}
	address := "http://127.0.0.1:" + strconv.Itoa(port)
	target := protocol.RefTarget("model-1", "")
	caller := modelconfig.Caller{UserID: "user-1", TenantID: "team-1"}

	// The process's own client was pointed at the gateway and opens it with
	// the made-up secret. The gateway answers it, though it has no model
	// store to resolve from in this test; a client that is not let in is told
	// so, and this one is not.
	_, err := client.Default().Resolve(t.Context(), caller, target)
	if failure := client.AsError(err); failure == nil || failure.Code != protocol.CodeUnavailable || strings.Contains(failure.Error(), "bearer token") {
		t.Errorf("the process's client got %v, want an answer of the gateway itself", err)
	}
	stranger := client.New(client.Options{BaseURL: address, Token: "another-secret"})
	_, err = stranger.Resolve(t.Context(), caller, target)
	if refusal := client.AsError(err); refusal == nil || refusal.Code != protocol.CodeUnauthorized || !errors.Is(err, gateway.ErrGatewayUnavailable) {
		t.Errorf("a client with another secret got %v, want to be refused at the door", err)
	}

	cancel()
	select {
	case err = <-served:
		if err != nil {
			t.Errorf("Run returned %v, want nil once its context was cancelled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the gateway did not stop once its context was cancelled")
	}

	// The gateway serves with the secret the process was told, and with
	// nothing else.
	shared.Store("")
	if err = Run(t.Context(), common.ServerTypeStandalone, "gateway", &bootstrap.ServerArgs{}); !errors.Is(err, errNotTold) {
		t.Errorf("Run without a secret = %v, want errNotTold", err)
	}
}

func TestUseGatewayTakesTheConfiguredSecretAndAddress(t *testing.T) {
	configure(t, "gateway:\n  url: 'https://gateway.example:9386'\n  token: 'configured-secret'\n")
	if err := UseGateway(); err != nil {
		t.Fatalf("UseGateway: %v", err)
	}
	if GatewayToken() != "configured-secret" {
		t.Errorf("the secret = %q, want the configured one: no secret can be made up for a gateway another process runs", GatewayToken())
	}

	// A configured secret is kept for the gateway of this process too, and
	// is not replaced by a made-up one.
	configure(t, "gateway:\n  token: 'configured-secret'\n")
	if err := UseGateway(); err != nil {
		t.Fatalf("UseGateway: %v", err)
	}
	if GatewayToken() != "configured-secret" {
		t.Errorf("the secret = %q, want the configured one", GatewayToken())
	}
}

func TestAGatewayAtAnotherAddressNeedsItsSecret(t *testing.T) {
	configure(t, "gateway:\n  url: 'http://gateway:9386'\n")
	if err := UseGateway(); !errors.Is(err, config.ErrGatewayWithoutToken) {
		t.Fatalf("UseGateway for a gateway at another address with no secret = %v, want ErrGatewayWithoutToken", err)
	}
	if GatewayToken() != "" {
		t.Errorf("a secret %q was kept for a gateway that cannot be reached", GatewayToken())
	}
}

func TestOwnGatewayIsGivenItsSecret(t *testing.T) {
	configure(t, "gateway:\n  host: 0.0.0.0\n")
	if err := OwnGateway(); !errors.Is(err, ErrNoToken) {
		t.Fatalf("OwnGateway without a secret = %v, want ErrNoToken", err)
	}
	// A gateway that is a process of its own is told an address too, in a
	// configuration it shares with the processes that use it. The address is
	// theirs to use; what it serves with is the configured secret.
	configure(t, "gateway:\n  url: 'http://gateway:9386'\n  token: 'configured-secret'\n")
	if err := OwnGateway(); err != nil {
		t.Fatalf("OwnGateway: %v", err)
	}
	if GatewayToken() != "configured-secret" {
		t.Errorf("the secret = %q, want the configured one", GatewayToken())
	}
}
