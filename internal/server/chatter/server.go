// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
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

// Package chatter runs chat-channel adapters independently of the API listeners.
package chatter

import (
	"context"
	"fmt"
	"net"
	"strconv"

	"hanhai-mingwei/internal/channels"
	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/engine/kvrocks"
	"hanhai-mingwei/internal/server"
	"hanhai-mingwei/internal/server/bootstrap"
)

// Run owns the channel runtime until cancellation, including adapter shutdown.
func Run(ctx context.Context, serverType common.ServerType, arguments *bootstrap.ServerArgs) error {
	if !kvrocks.IsEnabled() {
		return fmt.Errorf("chatter requires Kvrocks for shared channel runtime status")
	}
	api := server.GetConfig().GetAPIServerConfig()
	if api.Host == "" {
		return fmt.Errorf("API server host is required")
	}
	runtime, err := channels.Start(ctx, "http://"+net.JoinHostPort(api.Host, strconv.Itoa(api.HTTPPort)))
	if err != nil {
		return fmt.Errorf("start chat-channel: %w", err)
	}
	defer runtime.Stop()

	if serverType == common.ServerTypeChatter {
		common.Info("\n" + common.BrandBanner)
	}

	if hb := bootstrap.StartHeartbeat(common.ServerTypeChatter, fmt.Sprintf("chatter-%s", common.GenerateUUID()[:8]), 0, server.GetConfig().GetHeartbeatInterval()); hb != nil {
		defer hb.Wait()
		defer hb.Stop()
	}
	common.Info("Chat-channel service started")
	if arguments.Ready != nil {
		if err = arguments.Ready(); err != nil {
			return err
		}
	}
	<-ctx.Done()
	return nil
}
