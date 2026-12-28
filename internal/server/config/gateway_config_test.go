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

package config

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func gatewayViper(t *testing.T, yaml string) *viper.Viper {
	t.Helper()
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(yaml)); err != nil {
		t.Fatal(err)
	}
	v.SetEnvPrefix("HANHAI_MINGWEI")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	return v
}

func TestParseGatewayConfig(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		want GatewayConfig
	}{
		{name: "nothing configured is the gateway inside this process", want: GatewayConfig{Host: "127.0.0.1", Port: 9386}},
		{
			// A deployment template renders the empty string for an unset variable.
			name: "an address left empty says this process runs the gateway",
			yaml: "gateway:\n  url: ''\n",
			want: GatewayConfig{Host: "127.0.0.1", Port: 9386},
		},
		{
			name: "a gateway of another process",
			yaml: "gateway:\n  url: 'https://gateway.example:9386/'\n  token: ' shared-secret '\n",
			want: GatewayConfig{Host: "127.0.0.1", Port: 9386, URL: "https://gateway.example:9386", Token: "shared-secret"},
		},
		{
			name: "this process runs it for the others",
			yaml: "gateway:\n  host: ' 0.0.0.0 '\n  port: 9446\n  token: 'shared-secret'\n",
			want: GatewayConfig{Host: "0.0.0.0", Port: 9446, Token: "shared-secret"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{}
			if err := c.ParseGatewayConfig(gatewayViper(t, tc.yaml)); err != nil {
				t.Fatalf("ParseGatewayConfig: %v", err)
			}
			if got := c.GetGatewayConfig(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("the gateway settings = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseGatewayConfigReadsTheEnvironment(t *testing.T) {
	// A lone environment variable, with no section in the file, is honoured.
	t.Setenv("HANHAI_MINGWEI_GATEWAY_PORT", "9446")
	t.Setenv("HANHAI_MINGWEI_GATEWAY_TOKEN", "from-the-environment")
	c := &Config{}
	if err := c.ParseGatewayConfig(gatewayViper(t, "")); err != nil {
		t.Fatalf("ParseGatewayConfig: %v", err)
	}
	want := GatewayConfig{Host: "127.0.0.1", Port: 9446, Token: "from-the-environment"}
	if got := c.GetGatewayConfig(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the gateway settings = %+v, want %+v", got, want)
	}
}

func TestParseGatewayConfigRefusesWhatItCannotUse(t *testing.T) {
	for name, yaml := range map[string]string{
		"a port out of range":          "gateway:\n  port: 70000\n",
		"an address of another scheme": "gateway:\n  url: 'ftp://gateway:9386'\n",
		"an address with no host":      "gateway:\n  url: 'http://'\n",
		"an address with a route":      "gateway:\n  url: 'http://gateway:9386/v1'\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := (&Config{}).ParseGatewayConfig(gatewayViper(t, yaml)); err == nil {
				t.Fatal("ParseGatewayConfig accepted what it cannot use, want a refusal")
			}
		})
	}
	// The name of the gateway is read like the names of the other services.
	c := &Config{}
	c.ParseServerNames(gatewayViper(t, "gateway:\n  name: 'models-gateway'\n"))
	if got := c.GetServerName("gateway"); got == nil || *got != "models-gateway" {
		t.Fatalf("the gateway's name = %v, want models-gateway", got)
	}
}

func TestGatewayAddresses(t *testing.T) {
	for _, tc := range []struct {
		config    GatewayConfig
		embedded  bool
		listen    string
		reachable string
	}{
		{config: GatewayConfig{Host: "127.0.0.1", Port: 9386}, embedded: true, listen: "127.0.0.1:9386", reachable: "http://127.0.0.1:9386"},
		// A gateway bound to every address is reached on the loopback, as one with no address at all.
		{config: GatewayConfig{Host: "0.0.0.0", Port: 9386}, embedded: true, listen: "0.0.0.0:9386", reachable: "http://127.0.0.1:9386"},
		{config: GatewayConfig{Host: "::", Port: 9446}, embedded: true, listen: "[::]:9446", reachable: "http://127.0.0.1:9446"},
		{config: GatewayConfig{Host: "gateway", Port: 9386}, embedded: true, listen: "gateway:9386", reachable: "http://gateway:9386"},
		{config: GatewayConfig{Host: "127.0.0.1", Port: 9386, URL: "http://elsewhere:9386"}, embedded: false, listen: "127.0.0.1:9386", reachable: "http://elsewhere:9386"},
	} {
		if got := tc.config.Embedded(); got != tc.embedded {
			t.Errorf("%+v embedded = %v, want %v", tc.config, got, tc.embedded)
		}
		if got := tc.config.ListenAddr(); got != tc.listen {
			t.Errorf("%+v listens on %q, want %q", tc.config, got, tc.listen)
		}
		if got := tc.config.ReachableAt(); got != tc.reachable {
			t.Errorf("%+v is reached at %q, want %q", tc.config, got, tc.reachable)
		}
	}
}

func TestGatewayValidate(t *testing.T) {
	// A process that runs the gateway inside itself lacks nothing: it makes up the token.
	for _, config := range []GatewayConfig{
		{Host: "127.0.0.1", Port: 9386},
		{Host: "127.0.0.1", Port: 9386, Token: "shared-secret"},
		{Host: "127.0.0.1", Port: 9386, URL: "http://elsewhere:9386", Token: "shared-secret"},
	} {
		if err := config.Validate(); err != nil {
			t.Errorf("%+v does not validate: %v", config, err)
		}
	}
	// A gateway another process runs is opened with the configured token.
	elsewhere := GatewayConfig{Host: "127.0.0.1", Port: 9386, URL: "http://elsewhere:9386"}
	if err := elsewhere.Validate(); !errors.Is(err, ErrGatewayWithoutToken) {
		t.Errorf("a gateway at another address with no token = %v, want ErrGatewayWithoutToken", err)
	}
}
