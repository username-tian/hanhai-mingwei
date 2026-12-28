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

package protocol

import (
	"encoding/json"
	"fmt"

	"hanhai-mingwei/internal/entity/models"
)

// DecideRequest is what a decision call asks of the model.
//
// In-process a question is one of three Go types that spell themselves on
// JSON as an object with a "type". That spelling is what travels: an object
// cannot be read back into the Go interface the driver takes without knowing
// the type first, so the wire form names it.
type DecideRequest struct {
	// State is what the questions are about: a text, or any JSON value.
	State json.RawMessage `json:"state"`
	// Questions are the questions, each by the name its answer comes back
	// under.
	Questions map[string]Question `json:"questions"`
}

// Question is one typed question.
type Question struct {
	// Type is "noul" for a yes-or-no, "choice" for one of named choices, or
	// "score" for a place on an ordered scale.
	Type         string          `json:"type"`
	Instructions json.RawMessage `json:"instructions"`
	// Criteria describes the choices or the levels of the scale, and is null
	// where the question has none.
	Criteria json.RawMessage `json:"criteria"`
}

// DecideRequestOf is the wire form of what a decision call asks.
func DecideRequestOf(request *models.DecideRequest) (*DecideRequest, error) {
	if request == nil {
		return nil, nil
	}
	wire := &DecideRequest{Questions: make(map[string]Question, len(request.Questions))}
	var err error
	if wire.State, err = json.Marshal(request.State); err != nil {
		return nil, fmt.Errorf("encode the state of the decision: %w", err)
	}
	for id, question := range request.Questions {
		// Each question type spells itself on JSON with its type.
		raw, err := json.Marshal(question)
		if err != nil {
			return nil, fmt.Errorf("encode question %q: %w", id, err)
		}
		var spelled Question
		if err := json.Unmarshal(raw, &spelled); err != nil {
			return nil, fmt.Errorf("encode question %q: %w", id, err)
		}
		wire.Questions[id] = spelled
	}
	return wire, nil
}

// Model is the in-process form of what a decision call asks. A nil wire form
// stays nil.
func (r *DecideRequest) Model() (*models.DecideRequest, error) {
	if r == nil {
		return nil, nil
	}
	request := &models.DecideRequest{Questions: make(map[string]models.Question, len(r.Questions))}
	if len(r.State) > 0 {
		if err := json.Unmarshal(r.State, &request.State); err != nil {
			return nil, fmt.Errorf("read the state of the decision: %w", err)
		}
	}
	for id, question := range r.Questions {
		// The drivers hand a question on as the driver takes it, so a nil
		// instruction stays nil rather than becoming a nil interface with a
		// type.
		var instructions any
		if err := json.Unmarshal(question.Instructions, &instructions); err != nil {
			return nil, fmt.Errorf("read the instructions of question %q: %w", id, err)
		}
		switch question.Type {
		case "noul":
			noul := models.Noul{Instructions: instructions}
			if !isNull(question.Criteria) {
				var criteria models.NoulCriteria
				if err := json.Unmarshal(question.Criteria, &criteria); err != nil {
					return nil, fmt.Errorf("read the criteria of question %q: %w", id, err)
				}
				noul.Criteria = &criteria
			}
			request.Questions[id] = noul
		case "choice":
			var criteria any
			if err := json.Unmarshal(question.Criteria, &criteria); err != nil {
				return nil, fmt.Errorf("read the choices of question %q: %w", id, err)
			}
			request.Questions[id] = models.Choice{Instructions: instructions, Criteria: criteria}
		case "score":
			var criteria any
			if err := json.Unmarshal(question.Criteria, &criteria); err != nil {
				return nil, fmt.Errorf("read the levels of question %q: %w", id, err)
			}
			request.Questions[id] = models.Score{Instructions: instructions, Criteria: criteria}
		default:
			return nil, fmt.Errorf("question %q is of the unknown type %q", id, question.Type)
		}
	}
	return request, nil
}

func isNull(raw json.RawMessage) bool {
	return string(raw) == "null" || len(raw) == 0
}
