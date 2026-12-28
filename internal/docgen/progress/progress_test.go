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

package progress

import (
	"context"
	"slices"
	"testing"
	"time"
)

// A step told where nobody is told is nothing, whether nobody was put in the
// context or a teller that is not one was.
func TestAStepToldWhereNobodyIsToldIsNothing(t *testing.T) {
	Tell(t.Context(), Writing)
	Tell(WithTeller(t.Context(), nil), Writing)
}

// A teller is told of each step as it is told, in order, in the context it
// was given and in any made from it; it is not told in a context made beside
// it.
func TestATellerIsToldInOrderInTheContextItWasGivenAndThoseMadeFromIt(t *testing.T) {
	var told []Stage
	given := WithTeller(t.Context(), func(_ context.Context, stage Stage) { told = append(told, stage) })
	derived, cancel := context.WithTimeout(given, time.Minute)
	defer cancel()

	Tell(derived, Planning)
	Tell(derived, Writing)
	Tell(given, Layout)
	Tell(t.Context(), Export)

	if !slices.Equal(told, []Stage{Planning, Writing, Layout}) {
		t.Fatalf("the teller was told %v; want planning, writing and layout", told)
	}
}
