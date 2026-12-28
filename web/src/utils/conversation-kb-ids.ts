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

const ConversationKbIdsKeyPrefix = 'hanhai-mingwei.conversation-kb-ids';

type ConversationOwner = { tenantId: string; userId: string };

// The team and the user are part of the key, so a selection is only ever
// read back for the one it was made in.
export function conversationKbIdsKey(
  owner: ConversationOwner,
  sessionId: string,
) {
  return [
    ConversationKbIdsKeyPrefix,
    owner.tenantId,
    owner.userId,
    sessionId,
  ].join(':');
}

/** The knowledge bases a conversation was answered with; none when it kept none. */
export function readConversationKbIds(key: string): string[] {
  try {
    const ids: unknown = JSON.parse(localStorage.getItem(key) ?? '[]');
    return Array.isArray(ids)
      ? ids.filter((id): id is string => typeof id === 'string')
      : [];
  } catch {
    // Without browser storage a conversation opens without a selection.
    return [];
  }
}

/** Remembers a conversation's knowledge bases for when it is reopened; an empty selection forgets them. */
export function rememberConversationKbIds(key: string, kbIds: string[]) {
  try {
    if (kbIds.length === 0) {
      localStorage.removeItem(key);
    } else {
      localStorage.setItem(key, JSON.stringify(kbIds));
    }
  } catch {
    // Without browser storage the selection lasts as long as the page.
  }
}

/** Forgets the knowledge bases of every conversation; leaving a team calls this. */
export function forgetConversationKbIds() {
  try {
    Object.keys(localStorage)
      .filter((key) => key.startsWith(`${ConversationKbIdsKeyPrefix}:`))
      .forEach((key) => localStorage.removeItem(key));
  } catch {
    // Nothing to forget.
  }
}
