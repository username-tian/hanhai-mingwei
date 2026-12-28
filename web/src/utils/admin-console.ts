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

const WorkspaceLocationKey = 'hanhai-mingwei.workspace-location';

// The stored value becomes a link target, so it has to stay a path of this
// application and must not turn that link into a redirect elsewhere.
const isAppPath = (value: string | null): value is string =>
  !!value && value.length <= 2048 && /^\/[^/\\]/.test(value);

export function rememberWorkspaceLocation(location: {
  pathname: string;
  search: string;
}) {
  const target = `${location.pathname}${location.search}`;
  if (!isAppPath(target)) {
    return;
  }
  try {
    sessionStorage.setItem(WorkspaceLocationKey, target);
  } catch {
    // Without session storage the console returns to the home page.
  }
}

export function readWorkspaceLocation(): string | null {
  try {
    const stored = sessionStorage.getItem(WorkspaceLocationKey);
    return isAppPath(stored) ? stored : null;
  } catch {
    return null;
  }
}

export function forgetWorkspaceLocation() {
  try {
    sessionStorage.removeItem(WorkspaceLocationKey);
  } catch {
    // Nothing to forget.
  }
}

/** Told when the server refused an administration request. */
export const AdminConsoleRefusedEvent = 'hanhai-mingwei:admin-console-refused';

export function announceAdminConsoleRefused() {
  window.dispatchEvent(new Event(AdminConsoleRefusedEvent));
}
