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
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/viper"
)

// DefaultGatewayPort is the port the model gateway listens on when none is
// configured. 9380 to 9385 and 9388 are the other services'.
const DefaultGatewayPort = 9386

// ErrGatewayWithoutToken reports a process told to use a gateway run by
// another process and given no shared secret to open it with.
var ErrGatewayWithoutToken = errors.New("a model gateway at another address needs gateway.token: the shared secret it is opened with")

// GatewayConfig says where the model gateway is for this process. The gateway
// is the one process that talks to a model's provider; every other process
// asks it over HTTP and holds no provider's credential.
//
// A process told no address reaches the gateway that runs inside itself: the
// single-process server, which runs it among its services. A process told an
// address uses that gateway and runs none. A process that runs one service of
// the deployment alone is told an address, or has no gateway to reach.
type GatewayConfig struct {
	// Host is the address the gateway binds when this process runs it. The
	// default, the loopback, keeps it to the machine it runs on: the process
	// reaches it there, and nobody else can ask it for a model.
	Host string `mapstructure:"host"`
	// Port is the port the gateway listens on when this process runs it.
	Port int `mapstructure:"port"`
	// URL is the address of a gateway another process runs, such as
	// "http://gateway:9386". Empty means this process runs the gateway itself.
	URL string `mapstructure:"url"`
	// Token is the shared secret every request to the gateway carries. A
	// process that runs the gateway inside itself and is given none makes one
	// up for the two of them. A gateway run on its own refuses to start
	// without one, and so does a process told to use a gateway at another
	// address.
	Token string `mapstructure:"token"`
}

// ParseGatewayConfig reads the gateway section. Each setting is read by its
// full dotted key from the root viper, so a lone environment variable, such
// as HANHAI_MINGWEI_GATEWAY_PORT, is honoured with no section in the file.
func (c *Config) ParseGatewayConfig(v *viper.Viper) error {
	c.gateway = GatewayConfig{Host: "127.0.0.1", Port: DefaultGatewayPort}
	if v.IsSet("gateway.host") {
		c.gateway.Host = strings.TrimSpace(v.GetString("gateway.host"))
	}
	if v.IsSet("gateway.port") {
		port := v.GetInt("gateway.port")
		if port < MinPort || port > MaxPort {
			return fmt.Errorf("gateway.port must be in [%d, %d], not %d", MinPort, MaxPort, port)
		}
		c.gateway.Port = port
	}
	if v.IsSet("gateway.url") {
		address, err := gatewayAddress(v.GetString("gateway.url"))
		if err != nil {
			return err
		}
		c.gateway.URL = address
	}
	if v.IsSet("gateway.token") {
		c.gateway.Token = strings.TrimSpace(v.GetString("gateway.token"))
	}
	return nil
}

// gatewayAddress reads the address of a gateway another process runs. It is
// an http or https address and nothing more: the routes are the gateway's to
// name. The address is not repeated in a refusal, because an address can
// carry a credential.
func gatewayAddress(raw string) (string, error) {
	address := strings.TrimRight(strings.TrimSpace(raw), "/")
	// A setting that is present but empty, as a deployment template renders
	// for an unset variable, says the same as no setting: this process runs
	// the gateway.
	if address == "" {
		return "", nil
	}
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", fmt.Errorf("gateway.url must be the http or https address of the model gateway and nothing more, such as http://127.0.0.1:%d", DefaultGatewayPort)
	}
	return address, nil
}

// GetGatewayConfig returns a copy of the gateway settings.
func (c *Config) GetGatewayConfig() GatewayConfig {
	return c.gateway
}

// SetGatewayPort is the one way a port given on the command line reaches the
// settings the gateway is started from: GetGatewayConfig returns a copy.
func (c *Config) SetGatewayPort(port int) error {
	if port < MinPort || port > MaxPort {
		return fmt.Errorf("invalid port %d: must be in [%d, %d] (check --port or the gateway.port config key and its environment override)",
			port, MinPort, MaxPort)
	}
	c.gateway.Port = port
	return nil
}

// Embedded reports whether this process runs the gateway itself.
func (g GatewayConfig) Embedded() bool {
	return g.URL == ""
}

// ListenAddr is where the gateway this process runs listens.
func (g GatewayConfig) ListenAddr() string {
	return net.JoinHostPort(g.Host, strconv.Itoa(g.Port))
}

// ReachableAt is the address this process reaches the gateway at: the one
// another process runs, or its own. A gateway bound to every address is
// reached on the loopback.
func (g GatewayConfig) ReachableAt() string {
	if g.URL != "" {
		return g.URL
	}
	host := g.Host
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(g.Port))
}

// Validate reports what is missing to reach the gateway as configured. A
// gateway another process runs is opened with the configured token, since that
// is the only secret the two can share; a process that runs the gateway itself
// makes one up when none is configured, so it lacks nothing.
func (g GatewayConfig) Validate() error {
	if g.URL != "" && g.Token == "" {
		return ErrGatewayWithoutToken
	}
	return nil
}
