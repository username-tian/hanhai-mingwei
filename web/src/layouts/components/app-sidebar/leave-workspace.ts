/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { forgetWorkspaceLocation } from '@/utils/admin-console';
import { reloadWorkspace } from '@/utils/authorization-util';
import { forgetConversationKbIds } from '@/utils/conversation-kb-ids';
import { clearLlmCache } from '@/utils/llm-cache';
import { abortPendingRequests } from '@/utils/next-request';
import { forgetBuiltinCanvasIds } from './navigation';

// Ends the workspace this page shows and starts the application over on the
// assistant page. Nothing of the team left behind is carried over: the
// requests still in flight for it are cancelled, and what it kept in the
// browser besides the React Query cache is forgotten, which is the cached
// model list, the ids of its built-in canvases, the knowledge bases its
// conversations were answered with and the page the management console
// would return to. What lives in memory, such as a page's state, a
// stream still answering or a store, goes with the reload.
export function leaveWorkspace() {
  abortPendingRequests();
  clearLlmCache();
  forgetBuiltinCanvasIds();
  forgetConversationKbIds();
  forgetWorkspaceLocation();
  reloadWorkspace();
}
