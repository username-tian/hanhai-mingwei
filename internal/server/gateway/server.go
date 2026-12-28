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

// Package gateway is the model gateway as a service of a process. It is what
// the single-process server runs beside its other services, what the server
// runs alone in its gateway mode, and what the gateway binary runs.
//
// It also holds what any process needs to reach the gateway it is configured
// for: UseGateway points the process's client at it once the configuration is
// read, and keeps the shared secret the gateway of this process is opened
// with.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/client"
	"hanhai-mingwei/internal/server"
	"hanhai-mingwei/internal/server/bootstrap"
)

// ErrNoToken reports a gateway asked to serve without a shared secret. Every
// request would have to be refused, so it does not start.
var ErrNoToken = errors.New("the model gateway needs a shared secret: set gateway.token, or HANHAI_MINGWEI_GATEWAY_TOKEN")

// ErrNotTold reports a process asked to serve the gateway before it was told
// which shared secret opens it.
var errNotTold = errors.New("the model gateway was not told its shared secret: call UseGateway or OwnGateway first")

// shared is the secret this process opens the model gateway with, or an empty
// string before it was told.
var shared atomic.Value

// GatewayToken is the shared secret this process opens the model gateway with.
// It is empty in a process that was not told one.
func GatewayToken() string {
	token, _ := shared.Load().(string)
	return token
}

// UseGateway is called by every process that asks the gateway for models, once
// its configuration is read. It points the process's client at the gateway: the
// one another process runs at gateway.url, or the one this process runs itself
// and reaches on its own machine.
//
// A process that runs the gateway inside itself and is given no shared secret
// has one made up for the two of them: they are one process, and the secret
// never leaves it. A gateway another process runs has to be configured with
// the secret it is opened with, since that is the only way the two can share
// it.
func UseGateway() error {
	settings := server.GetConfig().GetGatewayConfig()
	if err := settings.Validate(); err != nil {
		return err
	}
	token := settings.Token
	if settings.Embedded() && token == "" {
		made, err := common.GenerateSecretKey()
		if err != nil {
			return fmt.Errorf("make up the model gateway's shared secret: %w", err)
		}
		token = made
	}
	return open(token)
}

// OwnGateway is for a process that is the gateway on its own. It is given the
// shared secret or refuses: the processes that use this gateway are given the
// same one, and none can be made up for them.
func OwnGateway() error {
	settings := server.GetConfig().GetGatewayConfig()
	if settings.Token == "" {
		return ErrNoToken
	}
	return open(settings.Token)
}

// open keeps the shared secret and points this process's client at the
// gateway.
func open(token string) error {
	shared.Store(token)
	settings := server.GetConfig().GetGatewayConfig()
	client.Configure(settings.ReachableAt(), token)
	return nil
}

// Run serves the model gateway until ctx is done, then stops it. It is the
// service's runner, shaped like the runners of the other services: ready, when
// it is not nil, is called once the address accepts connections. The gateway
// is opened with the shared secret the process was told, and serves the models
// of the metadata database.
func Run(ctx context.Context, serverType common.ServerType, _ string, arguments *bootstrap.ServerArgs) error {
	token := GatewayToken()
	if token == "" {
		return errNotTold
	}
	settings := server.GetConfig().GetGatewayConfig()
	if serverType == common.ServerTypeGateway {
		common.Info("\n" + common.BrandBanner)
	}
	common.Info(fmt.Sprintf("瀚海明微 model gateway version: %s", common.GetHanhaiMingweiVersion()))
	common.Info("Starting the model gateway",
		zap.String("addr", settings.ListenAddr()),
		zap.String("used_at", settings.ReachableAt()),
		zap.Bool("shared_secret_made_up", settings.Embedded() && settings.Token == ""))

	// A readiness that cannot be reported stops the gateway, and the stop
	// must not pass for a clean one.
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	var readyErr error
	err := gateway.Run(runCtx, gateway.New(nil), settings.ListenAddr(), token, func() {
		if arguments.Ready == nil {
			return
		}
		if readyErr = arguments.Ready(); readyErr != nil {
			stop()
		}
	})
	if readyErr != nil {
		return fmt.Errorf("report the model gateway readiness: %w", readyErr)
	}
	common.Info("Model gateway stopped")
	return err
}
