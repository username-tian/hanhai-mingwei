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

package gateway

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"hanhai-mingwei/internal/common"
	"hanhai-mingwei/internal/entity/models"
	"hanhai-mingwei/internal/gateway/protocol"
	"hanhai-mingwei/internal/modelconfig"
	"hanhai-mingwei/internal/permission"
)

// MaxBodyBytes is the most one request may carry. A call carries a document
// to read or a long conversation, whole.
const MaxBodyBytes = 64 << 20

// ShutdownGrace is how long a stopping gateway lets the calls in flight
// finish before it closes their connections.
const ShutdownGrace = 30 * time.Second

// ErrNoToken reports a gateway asked to serve without a shared secret. A
// gateway without one would be open to whoever can reach it, so it refuses.
var ErrNoToken = errors.New("the model gateway needs a shared secret: set gateway.token")

// server is the gateway's routes over a Service.
type server struct {
	svc   *Service
	token string
}

// NewServer is the gateway's routes over svc. Every route is open to whoever
// presents token and to nobody else. A token that is not the gateway's is
// answered as no token at all, and an empty token opens nothing: a gateway
// with no shared secret configured serves nobody.
func NewServer(svc *Service, token string) http.Handler {
	return &server{svc: svc, token: strings.TrimSpace(token)}
}

// Run serves the gateway on addr until ctx is done, then stops it: it takes no
// new call and gives the calls in flight ShutdownGrace to finish. ready, when
// it is not nil, is called once the address accepts connections. Run refuses
// an empty token.
func Run(ctx context.Context, svc *Service, addr, token string, ready func()) error {
	if strings.TrimSpace(token) == "" {
		return ErrNoToken
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen for the model gateway on %s: %w", addr, err)
	}
	httpServer := &http.Server{
		Handler: NewServer(svc, token),
		// A call takes as long as the model takes, a streamed completion
		// minutes, so nothing times a request out from here. Only a client
		// that never finishes sending its headers is cut off.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(listener) }()
	serving := listener.Addr().String()
	common.Info("Model gateway listening", zap.String("addr", serving))
	if ready != nil {
		ready()
	}

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-served:
	}
	common.Info("Stopping the model gateway", zap.String("addr", serving))
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownGrace)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		common.Warn("Calls still in flight at the model gateway were cut off", zap.String("addr", serving), zap.Error(err))
		_ = httpServer.Close()
	}
	if errors.Is(runErr, http.ErrServerClosed) {
		return nil
	}
	return runErr
}

// response is what a handler answers with. It notes whether anything was
// written, so a failure is answered as a document while nothing was sent and
// as the last frame of a stream once it began.
type response struct {
	http.ResponseWriter
	written bool
}

func (w *response) WriteHeader(status int) {
	w.written = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *response) Write(body []byte) (int, error) {
	w.written = true
	return w.ResponseWriter.Write(body)
}

// Flush sends what was written so far to the client, which is what makes a
// stream a stream.
func (w *response) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// ServeHTTP answers one request.
func (s *server) ServeHTTP(writer http.ResponseWriter, r *http.Request) {
	w := &response{ResponseWriter: writer}
	defer func() {
		if failure := recover(); failure != nil {
			s.crashed(w, r, failure)
		}
	}()
	if !s.opens(w, r) {
		return
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/v1/resolve":
		s.resolve(w, r)
	case r.Method == http.MethodPost && path == "/v1/relay":
		s.relay(w, r)
	case r.Method == http.MethodPost && path == "/v1/parse_document":
		s.parseDocument(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/v1/call/"):
		s.call(w, r, protocol.Kind(strings.TrimPrefix(path, "/v1/call/")), false)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/v1/stream/"):
		s.call(w, r, protocol.Kind(strings.TrimPrefix(path, "/v1/stream/")), true)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/v1/provider/"):
		s.provider(w, r, protocol.Operation(strings.TrimPrefix(path, "/v1/provider/")))
	default:
		writeError(w, protocol.NewError(protocol.CodeNotFound, "the gateway has no route %s %s", r.Method, path))
	}
}

// opens reports whether the request may be answered at all: it carries the
// gateway's shared secret, and there is one.
func (s *server) opens(w *response, r *http.Request) bool {
	presented, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	// A comparison in constant time gives away nothing about the token to
	// whoever tries wrong ones.
	if s.token != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(presented)), []byte(s.token)) == 1 {
		return true
	}
	writeError(w, protocol.NewError(protocol.CodeUnauthorized, "the request carries no bearer token that opens this gateway"))
	return false
}

// crashed keeps a panic in one request from taking the gateway, and every
// other call it is making, down.
func (s *server) crashed(w *response, r *http.Request, failure any) {
	err := fmt.Errorf("model gateway request %s %s panicked: %v", r.Method, r.URL.Path, failure)
	common.Error("A gateway request panicked", err, zap.String("stack", string(debug.Stack())))
	if !w.written {
		writeError(w, protocol.NewError(protocol.CodeUnavailable, "the gateway could not answer the request"))
	}
}

// readBody is the body of a request, which no request may make too long.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, *protocol.Error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err == nil {
		return body, nil
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, protocol.NewError(protocol.CodeBadRequest, "the request body is larger than the %d bytes a gateway request may carry", MaxBodyBytes)
	}
	return nil, protocol.NewError(protocol.CodeBadRequest, "read the request body: %v", err)
}

// decode reads a request's JSON into value.
func decode(body []byte, value any) *protocol.Error {
	if err := json.Unmarshal(body, value); err != nil {
		return protocol.NewError(protocol.CodeBadRequest, "the request is not the JSON the gateway reads: %v", err)
	}
	return nil
}

// writeJSON answers a request with a document.
func writeJSON(w http.ResponseWriter, status int, document any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(document)
}

// writeError answers a request the gateway did not serve as asked, with the
// status of its code.
func writeError(w http.ResponseWriter, failure *protocol.Error) {
	if failure.Code == protocol.CodeUnavailable {
		common.Warn("The model gateway could not answer a request", zap.String("message", failure.Message))
	}
	writeJSON(w, failure.Code.Status(), failure)
}

// writeFrame sends one frame of a stream as soon as it is written.
func writeFrame(w *response, frame protocol.StreamFrame) error {
	body, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	// The type is set before the first frame, which is what tells the reader
	// that the lines to come are frames.
	w.Header().Set("Content-Type", protocol.ContentType)
	if _, err := w.Write(append(body, '\n')); err != nil {
		return err
	}
	w.Flush()
	return nil
}

// wireCode is what the wire calls a gateway code.
func wireCode(code Code) protocol.Code {
	switch code {
	case CodeModelNotFound:
		return protocol.CodeNotFound
	case CodeModelNotAllowed:
		return protocol.CodeNotAllowed
	case CodeQuotaExceeded:
		return protocol.CodeQuotaExceeded
	case CodeUnavailable:
		return protocol.CodeUnavailable
	default:
		return protocol.CodeBadRequest
	}
}

// wireError is a failure in the form the wire carries it. A refusal is the
// gateway's own, with the limit it names when it is a quota and with the
// errors its own error wraps. Anything else is the model's provider failing the
// call, and its message is passed on as it is, with the HTTP status when the
// provider gave one.
func wireError(err error) *protocol.Error {
	var refusal *Error
	if errors.As(err, &refusal) {
		failure := protocol.NewError(wireCode(refusal.Code), "%s", err.Error())
		if refusal.Quota != nil {
			failure.Detail.Quota = &protocol.Quota{
				Scope: refusal.Quota.Scope, TenantID: refusal.Quota.TenantID, UserID: refusal.Quota.UserID,
				ModelID: refusal.Quota.ModelID, Period: refusal.Quota.Period, Metric: refusal.Quota.Metric,
				Used: refusal.Quota.Used, Limit: refusal.Quota.Limit,
			}
		}
		failure.Detail.Causes = causesOf(refusal.err)
		return failure
	}
	failure := protocol.NewError(protocol.CodeProviderError, "%s", err.Error())
	var status *models.APIStatusError
	if errors.As(err, &status) {
		failure.Detail.Status = status.Status
		// A driver that keeps the provider's body out of its message keeps it
		// out of the wire too.
		if status.Body != "" && strings.Contains(status.Error(), status.Body) {
			failure.Detail.Body = status.Body
		}
	}
	return failure
}

// causesOf names the errors a refusal's own error wraps that a caller branches
// on. They are the resolver's sentinels and the permission checker's: a caller
// that told a missing default from a refused permission before there was a
// wire between them still can.
func causesOf(err error) []string {
	if err == nil {
		return nil
	}
	var causes []string
	for _, cause := range []struct {
		name     string
		sentinel error
	}{
		{protocol.CauseNoDefaultModel, modelconfig.ErrNoDefaultModel},
		{protocol.CauseConfigUnavailable, modelconfig.ErrConfigUnavailable},
		{protocol.CauseRecordNotFound, gorm.ErrRecordNotFound},
		{protocol.CausePermissionDenied, permission.ErrPermissionDenied},
		{protocol.CauseResourceNotFound, permission.ErrResourceNotFound},
		{protocol.CauseMembershipNotFound, permission.ErrMembershipNotFound},
	} {
		if errors.Is(err, cause.sentinel) {
			causes = append(causes, cause.name)
		}
	}
	return causes
}

// reference is how a message names the model a target asked for.
func reference(target protocol.Target) string {
	if target.Inline != nil {
		return target.Inline.Provider + "/" + target.Inline.ModelName
	}
	if target.Ref != nil && strings.TrimSpace(*target.Ref) != "" {
		return *target.Ref
	}
	return "the default model"
}
