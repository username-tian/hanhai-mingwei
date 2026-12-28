//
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
//

package client

import "hanhai-mingwei/internal/modelconfig"

// ProviderRef is the reference to the first of the caller's team's active
// models of a type under a provider, by the provider's name or one of its
// aliases: "the team's MinerU model". It is passed where any model reference
// is, with the type asked for, and the gateway picks the model.
func ProviderRef(provider string) string {
	return modelconfig.ProviderRef(provider)
}
