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

package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"hanhai-mingwei/internal/common"
)

// clearResponseWriteDeadline removes http.Server.WriteTimeout from the current
// response so handlers that stream over minutes or compute before their first
// write (SSE, agentic chats) are not cut off mid-response by the connection
// write deadline.
//
// It reaches the deadline only through a writer http.ResponseController can
// unwrap. A middleware that swaps c.Writer for a wrapper the controller cannot
// see through turns this into a no-op, and every stream longer than the write
// timeout is then cut off with nothing in the log to say why: with a fast
// model that never showed, with a local one it ended each document generation.
// The failure is logged rather than discarded.
func clearResponseWriteDeadline(c *gin.Context) {
	if err := http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{}); err != nil {
		common.Warn("streaming response keeps the server write deadline: its writer cannot be unwrapped",
			zap.String("path", c.FullPath()),
			zap.Error(err),
		)
	}
}
