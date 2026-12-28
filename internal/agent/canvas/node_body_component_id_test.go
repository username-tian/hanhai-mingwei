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

package canvas

import (
	"context"
	"testing"

	"gorm.io/gorm"

	"hanhai-mingwei/internal/agent/runtime"
)

// nodeAskingComponent asks, from inside Invoke, which canvas node it is
// invoked for, the way a node that delivers a document tells its deliveries
// apart.
type nodeAskingComponent struct{ node string }

func (c *nodeAskingComponent) Name() string { return "node-asking" }

func (c *nodeAskingComponent) Invoke(ctx context.Context, _ *gorm.DB, in map[string]any) (map[string]any, error) {
	c.node = runtime.ComponentExecutionOptionsFromContext(ctx).ComponentID
	return in, nil
}

func (c *nodeAskingComponent) Stream(_ context.Context, _ map[string]any) (<-chan map[string]any, error) {
	return nil, nil
}

func (c *nodeAskingComponent) Inputs() map[string]string  { return nil }
func (c *nodeAskingComponent) Outputs() map[string]string { return nil }

// A component is told the canvas node it is invoked for, and two nodes of one
// class are told apart.
func TestAComponentIsToldTheNodeItRunsFor(t *testing.T) {
	first, second := &nodeAskingComponent{}, &nodeAskingComponent{}
	for _, invoked := range []struct {
		node string
		comp *nodeAskingComponent
	}{{"Generate:minutes", first}, {"Generate:summary", second}} {
		body := realComponentBody(invoked.node, "DocsGenerator", "", invoked.comp)
		if _, err := body(t.Context(), map[string]any{}); err != nil {
			t.Fatalf("invoke the node %s: %v", invoked.node, err)
		}
	}
	if first.node != "Generate:minutes" || second.node != "Generate:summary" {
		t.Fatalf("the nodes were told %q and %q", first.node, second.node)
	}
}
