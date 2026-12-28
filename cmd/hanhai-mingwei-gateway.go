//go:build ignore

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

// The model gateway as a binary of its own: the one process of a deployment
// that talks to a model's provider. The single-process server runs the gateway
// inside itself and needs none of this; it is for a deployment that keeps the
// gateway apart, with the other processes told its address and its shared
// secret.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"hanhai-mingwei/internal/common"
	gatewaypkg "hanhai-mingwei/internal/server/gateway"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	defer cancel()

	arguments, err := gatewaypkg.ParseArgs(os.Args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse arguments: %v\n", err)
		os.Exit(1)
	}
	switch {
	case *arguments.HelpFlag:
		gatewaypkg.PrintHelp()
	case *arguments.VersionFlag:
		fmt.Printf("瀚海明微 model gateway version: %s\n", common.GetHanhaiMingweiVersion())
	default:
		if err := gatewaypkg.Standalone(ctx, arguments); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to start the model gateway: %v\n", err)
			os.Exit(1)
		}
	}
}
