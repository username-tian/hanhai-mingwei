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

package gateway_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"hanhai-mingwei/internal/audit"
	"hanhai-mingwei/internal/entity"
	"hanhai-mingwei/internal/gateway"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
)

// The polls of a relay. A parser that answers a document later is asked for the
// result of the task it was given, until it has it. The request that gave it
// the task is the call; each reading of the result is a poll of it, recorded as
// one and counted as no call.

// relaySend is one of the client's ways to make a request of a provider's
// instance: Relay, or RelayPoll for the reading of a task's result.
type relaySend func(ctx context.Context, caller modelconfig.Caller, target protocol.Target, method, path string, header http.Header, body []byte) (int, string, io.ReadCloser, error)

// ask makes one request through the client and reads the provider's answer
// whole.
func ask(t *testing.T, b *relayBench, send relaySend, caller modelconfig.Caller, target protocol.Target, method, path string, header http.Header, body []byte) (int, string, []byte, error) {
	t.Helper()
	status, contentType, answered, err := send(t.Context(), caller, target, method, path, header, body)
	if err != nil {
		return 0, "", nil, err
	}
	defer answered.Close()
	raw, err := io.ReadAll(answered)
	if err != nil {
		t.Fatalf("read the answer of %s %s: %v", method, path, err)
	}
	return status, contentType, raw, nil
}

// oneCallADay holds the team to one call a day, on every model.
func oneCallADay(t *testing.T, b *relayBench) {
	t.Helper()
	if err := gateway.New(b.db).SetQuota(t.Context(), &entity.ModelQuota{TenantID: wireTeam, Period: entity.QuotaPeriodDay, MaxCalls: 1}); err != nil {
		t.Fatalf("set a quota: %v", err)
	}
}

// usageByType is what the usage holds, by the type its rows are kept under.
func (b *relayBench) usageByType(t *testing.T) map[string]entity.ModelUsage {
	t.Helper()
	usage := map[string]entity.ModelUsage{}
	for _, row := range b.usageRows(t) {
		usage[row.ModelType] = counted(row)
	}
	return usage
}

// relayRecords are the audit records of the relays among events, each with its
// detail read.
func relayRecords(t *testing.T, events *[]audit.Event) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, event := range *events {
		if event.Operation != "model.relay" {
			continue
		}
		record := map[string]any{"event": event}
		if err := json.Unmarshal(event.Detail, &record); err != nil {
			t.Fatalf("read the detail of a relay's record %s: %v", event.Detail, err)
		}
		records = append(records, record)
	}
	return records
}

func eventOf(record map[string]any) audit.Event { return record["event"].(audit.Event) }

// A poll is recorded under the model, for the caller, as a poll: the usage
// keeps it in a row of its own, and the audit record says it is one. It is no
// call, so a quota of one call lets the submission and every poll after it
// through, and refuses the next submission.
func TestARelayPollIsRecordedAndIsNoCall(t *testing.T) {
	b := newRelayBench(t)
	events := captureEvents(t)
	oneCallADay(t, b)
	caller := asRelayUser(wireUser)
	unlimited := protocol.RefTarget("model-unlimited", "ocr")
	header, body := relayForm(t, map[string]string{"backend": "pipeline"}, "file", document)

	// The request that gives the provider the document is the call.
	if _, _, _, err := ask(t, b, b.client.Relay, caller, unlimited, http.MethodPost, "file_parse", header, body); err != nil {
		t.Fatalf("the submission: %v", err)
	}
	// Every reading of the result goes through, and none of them is the call
	// past the quota.
	const polls = 3
	for i := 1; i <= polls; i++ {
		if _, _, _, err := ask(t, b, b.client.RelayPoll, caller, unlimited, http.MethodGet, "tasks/42/result", nil, nil); err != nil {
			t.Fatalf("poll %d: %v", i, err)
		}
	}
	if _, _, _, err := ask(t, b, b.client.Relay, caller, unlimited, http.MethodPost, "file_parse", header, body); !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("the submission past the quota = %v, want ErrQuotaExceeded", err)
	}

	// Every request but the refused one reached the provider, proved with the
	// instance's credential; a poll is the driver's own request for a result.
	asked := b.instance.asked()
	if len(asked) != 1+polls {
		t.Fatalf("the provider was asked for %d requests, want the submission and its %d polls", len(asked), polls)
	}
	for _, request := range asked {
		if request.Header.Get("Authorization") != "Bearer "+unlimitedToken {
			t.Errorf("%s %s was proved with %q, want the instance's credential", request.Method, request.Target, request.Header.Get("Authorization"))
		}
	}
	if asked[0].Method != http.MethodPost || asked[0].Target != "/file_parse" {
		t.Errorf("the submission = %s %s, want POST /file_parse", asked[0].Method, asked[0].Target)
	}
	for _, request := range asked[1:] {
		if request.Method != http.MethodGet || request.Target != "/tasks/42/result" || len(request.Body) != 0 {
			t.Errorf("a poll = %s %s with a body of %d bytes, want GET /tasks/42/result with none", request.Method, request.Target, len(request.Body))
		}
	}

	// The usage keeps the call and the polls in rows of their own, each under
	// the model and for the caller.
	want := map[string]entity.ModelUsage{
		"relay": {
			TenantID: wireTeam, UserID: wireUser, ModelID: "model-unlimited", ModelName: "Unlimited-OCR-2",
			ProviderName: "Unlimited-OCR-2", ModelType: "relay", Succeeded: true, Calls: 1,
		},
		"relay_poll": {
			TenantID: wireTeam, UserID: wireUser, ModelID: "model-unlimited", ModelName: "Unlimited-OCR-2",
			ProviderName: "Unlimited-OCR-2", ModelType: "relay_poll", Succeeded: true, Calls: polls,
		},
	}
	usage := b.usageByType(t)
	if len(usage) != len(want) {
		t.Fatalf("the usage rows = %+v, want one call and %d polls", b.usageRows(t), polls)
	}
	for usageType, row := range want {
		if usage[usageType] != row {
			t.Errorf("the usage under %s = %+v, want %+v", usageType, usage[usageType], row)
		}
	}
	// What the usage is summed to says the same: one call, and the polls apart.
	service := gateway.New(b.db)
	total, err := service.UsageTotal(t.Context(), gateway.UsageFilter{TenantID: wireTeam})
	if err != nil || total.Calls != 1 || total.SucceededCalls != 1 || total.Polls != polls {
		t.Fatalf("the usage of the team = %+v, %v, want 1 call and %d polls", total, err, polls)
	}
	report, err := service.UsageReport(t.Context(), gateway.UsageReportQuery{TenantID: wireTeam, GroupBy: gateway.GroupByType})
	if err != nil || len(report.Rows) != 2 || report.Total != total {
		t.Fatalf("the usage by type = %+v, %v, want two rows summing to %+v", report, err, total)
	}
	for _, row := range report.Rows {
		wantCalls, wantPolls := int64(1), int64(0)
		if row.ModelType == "relay_poll" {
			wantCalls, wantPolls = 0, int64(polls)
		} else if row.ModelType != "relay" {
			t.Errorf("the usage is kept under %q too, want relay and relay_poll alone", row.ModelType)
			continue
		}
		if row.Calls != wantCalls || row.Polls != wantPolls {
			t.Errorf("the usage under %s = %+v, want %d calls and %d polls", row.ModelType, row.UsageTotals, wantCalls, wantPolls)
		}
	}

	// The audit record of each poll says it is one, and that of the submission
	// says it is no poll.
	records := relayRecords(t, events)
	if len(records) != 1+polls {
		t.Fatalf("%d relays were recorded, want the submission and its %d polls: %+v", len(records), polls, *events)
	}
	recorded := 0
	for _, record := range records {
		event := eventOf(record)
		if event.ResourceID != "model-unlimited" || event.UserID != wireUser || event.TenantID != wireTeam || event.StatusCode != http.StatusOK {
			t.Errorf("the record = %+v, want the caller's request on the model", event)
		}
		poll, _ := record["poll"].(bool)
		if poll != (record["relay_path"] == "tasks/42/result") {
			t.Errorf("the record of %s %s says poll = %v", record["relay_method"], record["relay_path"], poll)
		}
		if !poll {
			if _, said := record["poll"]; said || record["model_type"] != "relay" {
				t.Errorf("the record of the submission = %s, want a call that is no poll", event.Detail)
			}
			continue
		}
		recorded++
		if record["model_type"] != "relay_poll" || record["relay_method"] != "GET" {
			t.Errorf("the record of a poll = %s, want it marked as one", event.Detail)
		}
	}
	if recorded != polls {
		t.Errorf("%d records are marked as polls, want %d", recorded, polls)
	}
}

// SoMark is asked for its result by a POST that names the task, and carries the
// instance's key in its form. It is a poll the same way.
func TestSoMarksResultCheckIsAPoll(t *testing.T) {
	b := newRelayBench(t)
	oneCallADay(t, b)
	caller := asRelayUser(wireUser)
	somark := protocol.RefTarget("model-somark", "ocr")
	header, body := relayForm(t, map[string]string{"api_key": protocol.RelayCredential}, "file", document)
	form := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	check := []byte("task_id=42&api_key=" + url.QueryEscape(protocol.RelayCredential))

	submit := func() error {
		_, _, _, err := ask(t, b, b.client.Relay, caller, somark, http.MethodPost, "/parse/async", header, body)
		return err
	}
	if err := submit(); err != nil {
		t.Fatalf("the submission: %v", err)
	}
	const polls = 2
	for i := 1; i <= polls; i++ {
		if _, _, _, err := ask(t, b, b.client.RelayPoll, caller, somark, http.MethodPost, "/parse/async_check", form, check); err != nil {
			t.Fatalf("poll %d: %v", i, err)
		}
	}
	if err := submit(); !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("the submission past the quota = %v, want ErrQuotaExceeded", err)
	}

	asked := b.instance.asked()
	if len(asked) != 1+polls {
		t.Fatalf("the provider was asked for %d requests, want the submission and its %d polls", len(asked), polls)
	}
	for _, request := range asked[1:] {
		fields, err := url.ParseQuery(string(request.Body))
		if err != nil || request.Target != "/parse/async_check" {
			t.Fatalf("a poll = %s %s, want POST /parse/async_check with a form", request.Method, request.Target)
		}
		if fields.Get("task_id") != "42" || fields.Get("api_key") != somarkKey {
			t.Errorf("the form of a poll = %s, want the task and the instance's key", request.Body)
		}
	}
	usage := b.usageByType(t)
	if len(usage) != 2 || usage["relay"].Calls != 1 || usage["relay_poll"].Calls != polls {
		t.Fatalf("the usage rows = %+v, want one call and %d polls", b.usageRows(t), polls)
	}
}

// A service that needs no credential is reached at an address the caller has,
// with no saved model. Its task is polled the same way, and counted the same.
func TestTheCallersOwnServiceIsPolledToo(t *testing.T) {
	b := newRelayBench(t)
	oneCallADay(t, b)
	caller := asRelayUser(wireUser)
	inline := protocol.InlineTarget(protocol.Inline{Provider: "Unlimited-OCR-2", ModelName: "Unlimited-OCR-2", BaseURL: b.address})
	header, body := relayForm(t, map[string]string{"backend": "pipeline"}, "file", document)

	if _, _, _, err := ask(t, b, b.client.Relay, caller, inline, http.MethodPost, "file_parse", header, body); err != nil {
		t.Fatalf("the submission: %v", err)
	}
	if _, _, _, err := ask(t, b, b.client.RelayPoll, caller, inline, http.MethodGet, "tasks/42/result", nil, nil); err != nil {
		t.Fatalf("the poll: %v", err)
	}
	if _, _, _, err := ask(t, b, b.client.Relay, caller, inline, http.MethodPost, "file_parse", header, body); !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("the submission past the quota = %v, want ErrQuotaExceeded", err)
	}
	usage := b.usageByType(t)
	if len(usage) != 2 || usage["relay"].Calls != 1 || usage["relay_poll"].Calls != 1 {
		t.Fatalf("the usage rows = %+v, want one call and one poll under no model", b.usageRows(t))
	}
	for usageType, row := range usage {
		if row.ModelID != "" || row.UserID != wireUser || row.TenantID != wireTeam {
			t.Errorf("the usage under %s = %+v, want the caller's, under no saved model", usageType, row)
		}
	}
}

// The rule of a poll route, read as the gateway reads it: the provider's
// driver, its method, and the segments of its path, from the root of the
// instance's address or appended to it as it was saved. Nothing with a query is
// one, and nothing a segment away from the route is.
func TestRelayPollRoute(t *testing.T) {
	unlimited, somark := "unlimited_ocr", "somark"
	for name, tc := range map[string]struct {
		driver, method, path string
		poll                 bool
	}{
		"Unlimited-OCR-2's result, appended to the address":  {unlimited, http.MethodGet, "tasks/42/result", true},
		"Unlimited-OCR-2's result, from the root":            {unlimited, http.MethodGet, "/tasks/42/result", true},
		"the driver named in any case":                       {"Unlimited_OCR", http.MethodGet, "tasks/42/result", true},
		"SoMark's check, from the root":                      {somark, http.MethodPost, "/parse/async_check", true},
		"SoMark's check, appended to the address":            {somark, http.MethodPost, "parse/async_check", true},
		"Unlimited-OCR-2's result posted":                    {unlimited, http.MethodPost, "tasks/42/result", false},
		"Unlimited-OCR-2's result with no task":              {unlimited, http.MethodGet, "tasks//result", false},
		"Unlimited-OCR-2's result with no task segment":      {unlimited, http.MethodGet, "tasks/result", false},
		"Unlimited-OCR-2's result with a query":              {unlimited, http.MethodGet, "tasks/42/result?wait=true", false},
		"Unlimited-OCR-2's result with a slash after":        {unlimited, http.MethodGet, "tasks/42/result/", false},
		"Unlimited-OCR-2's submission":                       {unlimited, http.MethodPost, "file_parse", false},
		"SoMark's check read":                                {somark, http.MethodGet, "/parse/async_check", false},
		"SoMark's submission":                                {somark, http.MethodPost, "/parse/async", false},
		"a result of a provider that answers as it is asked": {"mineru", http.MethodGet, "tasks/42/result", false},
		"a provider with no driver":                          {"", http.MethodPost, "/parse/async_check", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := protocol.RelayPollRoute(tc.driver, tc.method, tc.path); got != tc.poll {
				t.Errorf("RelayPollRoute(%q, %s, %q) = %v, want %v", tc.driver, tc.method, tc.path, got, tc.poll)
			}
		})
	}
}

// Only the request by which a provider is asked for a task's result is a poll,
// and only of the providers whose parser answers a document later. A request
// that says it is a poll and is not one is refused before the provider is asked
// anything, and is recorded nowhere: a poll is not held to the quotas, and no
// request that does the provider's work may go as one.
func TestRelayRefusesAPollThatReadsNoResult(t *testing.T) {
	b := newRelayBench(t)
	events := captureEvents(t)
	caller := asRelayUser(wireUser)
	unlimited := protocol.RefTarget("model-unlimited", "ocr")
	somark := protocol.RefTarget("model-somark", "ocr")
	inline := protocol.InlineTarget(protocol.Inline{Provider: "MonkeyOCRv2", ModelName: "MonkeyOCRv2-Parsing", BaseURL: b.address})
	for name, tc := range map[string]struct {
		target       protocol.Target
		method, path string
	}{
		"the submission of Unlimited-OCR-2":     {unlimited, http.MethodPost, "file_parse"},
		"a file parse of Unlimited-OCR-2 read":  {unlimited, http.MethodGet, "file_parse"},
		"the models of Unlimited-OCR-2 listed":  {unlimited, http.MethodGet, "models"},
		"its result read with a query":          {unlimited, http.MethodGet, "tasks/42/result?wait=true"},
		"its result read with no task":          {unlimited, http.MethodGet, "tasks//result"},
		"another of its task routes":            {unlimited, http.MethodGet, "tasks/42/results"},
		"its task route with a slash after":     {unlimited, http.MethodGet, "tasks/42/result/"},
		"the submission of SoMark":              {somark, http.MethodPost, "/parse/async"},
		"SoMark's check read with GET":          {somark, http.MethodGet, "/parse/async_check"},
		"a result read of MinerU":               {protocol.RefTarget("model-mineru", "ocr"), http.MethodGet, "tasks/42/result"},
		"a check of a provider with no driver":  {protocol.RefTarget("model-opendataloader", "ocr"), http.MethodPost, "/parse/async_check"},
		"a result read of a caller's own model": {inline, http.MethodGet, "tasks/42/result"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, _, err := ask(t, b, b.client.RelayPoll, caller, tc.target, tc.method, tc.path, nil, nil)
			if !refusedWith(t, err, protocol.CodeBadRequest) || !strings.Contains(err.Error(), "is not one") {
				t.Fatalf("a poll asked as %s %s = %v, want bad_request saying it is no poll", tc.method, tc.path, err)
			}
		})
	}
	if asked := b.instance.asked(); len(asked) != 0 {
		t.Fatalf("the provider was asked for %d requests, want none", len(asked))
	}
	if rows := b.usageRows(t); len(rows) != 0 {
		t.Fatalf("the usage rows = %+v, want none: nothing was relayed", rows)
	}
	if records := relayRecords(t, events); len(records) != 0 {
		t.Fatalf("%d relays were recorded, want none", len(records))
	}
}

// The flag is the caller's to give: a reading of a result that is not asked as
// a poll is a call like any other request.
func TestAResultReadThatIsNotCalledAPollIsACall(t *testing.T) {
	b := newRelayBench(t)
	oneCallADay(t, b)
	caller, unlimited := asRelayUser(wireUser), protocol.RefTarget("model-unlimited", "ocr")
	if _, _, _, err := ask(t, b, b.client.Relay, caller, unlimited, http.MethodGet, "tasks/42/result", nil, nil); err != nil {
		t.Fatalf("the first reading: %v", err)
	}
	if _, _, _, err := ask(t, b, b.client.Relay, caller, unlimited, http.MethodGet, "tasks/42/result", nil, nil); !errors.Is(err, gateway.ErrQuotaExceeded) {
		t.Fatalf("the reading past the quota = %v, want ErrQuotaExceeded", err)
	}
	if usage := b.usageByType(t); len(usage) != 1 || usage["relay"].Calls != 1 {
		t.Fatalf("the usage rows = %+v, want one call and no poll", b.usageRows(t))
	}
}

// A poll is held to the model's allow list as any request is.
func TestAPollIsHeldToTheAllowList(t *testing.T) {
	b := newRelayBench(t)
	if err := b.db.Create(&entity.ModelAllowedUser{ID: "allow-unlimited", ModelID: "model-unlimited", UserID: wireOwner}).Error; err != nil {
		t.Fatalf("seed the allow list: %v", err)
	}
	unlimited := protocol.RefTarget("model-unlimited", "ocr")
	if _, _, _, err := ask(t, b, b.client.RelayPoll, asRelayUser(wireUser), unlimited, http.MethodGet, "tasks/42/result", nil, nil); !errors.Is(err, gateway.ErrModelNotAllowed) {
		t.Fatalf("a poll by a user off the allow list = %v, want gateway.ErrModelNotAllowed", err)
	}
	if asked := b.instance.asked(); len(asked) != 0 {
		t.Fatalf("the provider was asked for %d requests, want none", len(asked))
	}
	// The team's owner manages its models, and is not held by the list.
	if _, _, _, err := ask(t, b, b.client.RelayPoll, asRelayUser(wireOwner), unlimited, http.MethodGet, "tasks/42/result", nil, nil); err != nil {
		t.Fatalf("the owner's poll: %v", err)
	}
	if usage := b.usageByType(t); len(usage) != 1 || usage["relay_poll"].Calls != 1 {
		t.Fatalf("the usage rows = %+v, want the owner's one poll", b.usageRows(t))
	}
}
