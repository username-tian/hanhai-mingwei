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
 *
 */

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import message from '@/components/ui/message';
import i18n from '@/locales/config';
import { AgentKeys, useRollbackBuiltinApp } from '../use-agent-request';

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { success: jest.fn(), error: jest.fn() },
}));

jest.mock('@/services/agent-service', () => ({
  __esModule: true,
  default: {
    applyVersion: jest.fn(),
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

// rollbackApp rolls app-1 back to version-1 once and reports how it ended.
async function rollbackApp() {
  const { wrapper, invalidate } = queryClientWrapper();
  const { result } = renderHook(() => useRollbackBuiltinApp(), { wrapper });
  let rolledBack = false;
  await act(async () => {
    rolledBack = await result.current.rollbackBuiltinApp({
      appId: 'app-1',
      versionId: 'version-1',
    });
  });
  return { rolledBack, invalidate };
}

beforeEach(() => {
  jest.clearAllMocks();
});

describe('useRollbackBuiltinApp', () => {
  it('asks the server to roll the app back and says that it was rolled back', async () => {
    agentService.applyVersion.mockResolvedValue({ data: { code: 0 } });

    const { rolledBack, invalidate } = await rollbackApp();

    expect(rolledBack).toBe(true);
    expect(agentService.applyVersion).toHaveBeenCalledWith(
      {
        agentId: 'app-1',
        versionId: 'version-1',
        skipGlobalErrorNotification: true,
      },
      true,
    );
    expect(message.success).toHaveBeenCalledWith(i18n.t('apps.rolledBack'));
    expect(message.error).not.toHaveBeenCalled();
    // The catalogue says which version the app runs now.
    expect(invalidate).toHaveBeenCalledWith({
      queryKey: AgentKeys.builtinApps(),
    });
  });

  it('shows the reason the server gave for refusing a rollback', async () => {
    agentService.applyVersion.mockResolvedValue({
      data: { code: 102, message: 'Only a team administrator may roll back' },
    });

    const { rolledBack, invalidate } = await rollbackApp();

    expect(rolledBack).toBe(false);
    expect(message.error).toHaveBeenCalledWith(
      'Only a team administrator may roll back',
    );
    expect(message.success).not.toHaveBeenCalled();
    expect(invalidate).not.toHaveBeenCalledWith({
      queryKey: AgentKeys.builtinApps(),
    });
  });

  it('says a rollback failed when the server gave no reason', async () => {
    agentService.applyVersion.mockResolvedValue({ data: { code: 500 } });

    const { rolledBack } = await rollbackApp();

    expect(rolledBack).toBe(false);
    expect(message.error).toHaveBeenCalledWith(i18n.t('apps.rollbackFailed'));
    expect(message.success).not.toHaveBeenCalled();
  });

  it('says a rollback failed when no answer came back', async () => {
    agentService.applyVersion.mockRejectedValue(new Error('Failed to fetch'));

    const { rolledBack } = await rollbackApp();

    expect(rolledBack).toBe(false);
    expect(message.error).toHaveBeenCalledWith(i18n.t('apps.rollbackFailed'));
    expect(message.success).not.toHaveBeenCalled();
  });

  it('adds no message when the session was signed out', async () => {
    agentService.applyVersion.mockRejectedValue({ response: { status: 401 } });

    const { rolledBack } = await rollbackApp();

    expect(rolledBack).toBe(false);
    expect(message.error).not.toHaveBeenCalled();
    expect(message.success).not.toHaveBeenCalled();
  });
});
