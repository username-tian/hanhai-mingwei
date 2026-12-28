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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import message from '@/components/ui/message';
import i18n from '@/locales/config';
import { AgentKeys, usePublishBuiltinApp } from '../use-agent-request';

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { success: jest.fn(), error: jest.fn() },
}));

jest.mock('@/services/agent-service', () => ({
  __esModule: true,
  default: {
    publishAgent: jest.fn(),
  },
}));

// eslint-disable-next-line @typescript-eslint/no-var-requires
const agentService = require('@/services/agent-service').default;

// queryClientWrapper wraps a hook in providers around a query client of its
// own, whose invalidations it reports.
function queryClientWrapper() {
  const queryClient = new QueryClient();
  const invalidate = jest.spyOn(queryClient, 'invalidateQueries');
  const wrapper = ({ children }: { children?: React.ReactNode }) => (
    <MemoryRouter>
      <QueryClientProvider client={queryClient}>
        {children}
      </QueryClientProvider>
    </MemoryRouter>
  );
  return { wrapper, invalidate };
}

// releaseApp releases app-1 once and reports how the release ended.
async function releaseApp() {
  const { wrapper, invalidate } = queryClientWrapper();
  const { result } = renderHook(() => usePublishBuiltinApp(), { wrapper });
  let released = false;
  await act(async () => {
    released = await result.current.publishBuiltinApp({ appId: 'app-1' });
  });
  return { released, invalidate };
}

beforeEach(() => {
  jest.clearAllMocks();
});

describe('usePublishBuiltinApp', () => {
  it('asks the server to release the app and says that it was released', async () => {
    agentService.publishAgent.mockResolvedValue({ data: { code: 0 } });

    const { released, invalidate } = await releaseApp();

    expect(released).toBe(true);
    expect(agentService.publishAgent).toHaveBeenCalledWith(
      { agentId: 'app-1', skipGlobalErrorNotification: true },
      true,
    );
    expect(message.success).toHaveBeenCalledWith(i18n.t('apps.released'));
    expect(message.error).not.toHaveBeenCalled();
    expect(invalidate).toHaveBeenCalledWith({
      queryKey: AgentKeys.builtinApps(),
    });
  });

  it('shows the reason the server gave for refusing a release', async () => {
    agentService.publishAgent.mockResolvedValue({
      data: { code: 102, message: 'Only a team administrator may release' },
    });

    const { released } = await releaseApp();

    expect(released).toBe(false);
    expect(message.error).toHaveBeenCalledWith(
      'Only a team administrator may release',
    );
    expect(message.success).not.toHaveBeenCalled();
  });

  it('says a release failed when the server gave no reason', async () => {
    agentService.publishAgent.mockResolvedValue({ data: { code: 500 } });

    const { released } = await releaseApp();

    expect(released).toBe(false);
    expect(message.error).toHaveBeenCalledWith(i18n.t('apps.releaseFailed'));
    expect(message.success).not.toHaveBeenCalled();
  });

  it('says a release failed when no answer came back', async () => {
    agentService.publishAgent.mockRejectedValue(new Error('Failed to fetch'));

    const { released } = await releaseApp();

    expect(released).toBe(false);
    expect(message.error).toHaveBeenCalledWith(i18n.t('apps.releaseFailed'));
    expect(message.success).not.toHaveBeenCalled();
  });

  it('adds no message when the session was signed out', async () => {
    agentService.publishAgent.mockRejectedValue({ response: { status: 401 } });

    const { released } = await releaseApp();

    expect(released).toBe(false);
    expect(message.error).not.toHaveBeenCalled();
    expect(message.success).not.toHaveBeenCalled();
  });
});
