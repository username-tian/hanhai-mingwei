import notification from '@/utils/notification';
import { PermissionRefusedEvent } from '../server-error';

jest.mock('@/utils/notification', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));

const mockError = notification.error as jest.Mock;
const QuotaMessage =
  'the day tokens quota for team t1 on model m1 is exceeded: 1000 of 1000 tokens used';

type RequestModule = typeof import('../next-request');

/** Loads the request instance with its transport replaced by `respond`. */
function loadRequest(respond: () => unknown) {
  const adapter = jest.fn(() => Promise.reject(respond()));
  let mod!: RequestModule;
  // The isolated registry gets its own copy of axios, so the transport is
  // replaced on that copy, before the request instance is built from it.
  jest.isolateModules(() => {
    jest.requireActual('axios').defaults.adapter = adapter;
    mod = jest.requireActual('../next-request');
  });
  return mod;
}

function refused(status: number, message: string, url: string) {
  const config = { url };
  return {
    config,
    message: `Request failed with status code ${status}`,
    response: {
      status,
      statusText: 'Error',
      config,
      data: { code: status, message, data: null },
    },
  };
}

describe('request error notification', () => {
  beforeEach(() => {
    mockError.mockReset();
  });

  it.each([
    [403, 'you are not allowed to use this model'],
    [429, QuotaMessage],
    [503, '模型网关不可用，请稍后重试'],
  ])(
    "shows the gateway's words for a %s answered before any frame",
    async (status, message) => {
      const url = '/api/v1/agents/agent-1/components/Agent:LLM/debug';
      const { default: request } = loadRequest(() =>
        refused(status, message, url),
      );

      await expect(request({ url })).rejects.toBeDefined();

      expect(mockError).toHaveBeenCalledTimes(1);
      expect(mockError.mock.calls[0][0]).toMatchObject({
        description: message,
        duration: 10,
      });
      expect(mockError.mock.calls[0][0].message).toContain(`${status}: ${url}`);
    },
  );

  it('falls back to the status text when the server said nothing', async () => {
    const { default: request, RetcodeMessage } = loadRequest(() =>
      refused(500, '', '/api/v1/datasets/search'),
    );

    await expect(
      request({ url: '/api/v1/datasets/search' }),
    ).rejects.toBeDefined();

    expect(mockError).toHaveBeenCalledWith({
      message: expect.stringContaining('500: /api/v1/datasets/search'),
      description: RetcodeMessage[500],
      duration: undefined,
    });
  });

  it('tells the page that a refusal may mean its permissions changed', async () => {
    const refusedListener = jest.fn();
    window.addEventListener(PermissionRefusedEvent, refusedListener);
    const { default: request } = loadRequest(() =>
      refused(403, 'Permission denied', '/api/v1/datasets'),
    );

    await expect(request({ url: '/api/v1/datasets' })).rejects.toBeDefined();

    expect(refusedListener).toHaveBeenCalledTimes(1);
    window.removeEventListener(PermissionRefusedEvent, refusedListener);
  });

  it('raises no permission alarm for a failure that is not a refusal', async () => {
    const refusedListener = jest.fn();
    window.addEventListener(PermissionRefusedEvent, refusedListener);
    const { default: request } = loadRequest(() =>
      refused(500, '', '/api/v1/datasets'),
    );

    await expect(request({ url: '/api/v1/datasets' })).rejects.toBeDefined();

    expect(refusedListener).not.toHaveBeenCalled();
    window.removeEventListener(PermissionRefusedEvent, refusedListener);
  });
});

jest.mock('@/utils/authorization-util', () => ({
  __esModule: true,
  ...jest.requireActual('@/utils/authorization-util'),
  redirectToLogin: jest.fn(),
}));

describe('authentication failures belong to the request that was sent', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  afterEach(() => {
    window.history.replaceState({}, '', '/');
    jest.requireActual('../authorization-util').default.removeAll();
  });

  it.each([true, false])(
    'clears a rejected current login only if it has not changed (switched: %s)',
    async (switched) => {
      const member = jest.requireActual('../authorization-util').default;
      member.setAuthorization('synthetic-original');
      const adapter = jest.fn(async (config) => {
        if (switched) member.setAuthorization('synthetic-new');
        throw { config, response: { config, status: 401, data: {} } };
      });
      let request!: RequestModule['default'];
      let login!: jest.Mock;
      jest.isolateModules(() => {
        jest.requireActual('axios').defaults.adapter = adapter;
        request = jest.requireActual('../next-request').default;
        login = jest.requireMock('../authorization-util').redirectToLogin;
      });
      await expect(request.get('/api/v1/generated-documents/doc-7/download'))
        .rejects.toBeDefined();
      expect(member.getAuthorization()).toBe(switched ? 'synthetic-new' : '');
      expect(login).toHaveBeenCalledTimes(switched ? 0 : 1);
      expect(adapter).toHaveBeenCalledTimes(1);
    },
  );

  it.each(['http', 'business'])(
    'does not sign out the member on a shared-link %s denial',
    async (kind) => {
      window.history.replaceState({}, '', '/agent/share?auth=synthetic-share');
      const member = jest.requireActual('../authorization-util').default;
      member.setAuthorization('synthetic-member');
      const adapter = jest.fn(async (config) => {
        const data = { code: 401, message: 'Access denied' };
        if (kind === 'http') {
          throw { config, response: { config, status: 401, data } };
        }
        return { config, data, status: 200, statusText: 'OK', headers: {} };
      });
      let request!: RequestModule['default'];
      let login!: jest.Mock;
      jest.isolateModules(() => {
        jest.requireActual('axios').defaults.adapter = adapter;
        request = jest.requireActual('../next-request').default;
        login = jest.requireMock('../authorization-util').redirectToLogin;
      });
      const response = request.get('/api/v1/agentbots/sample/inputs');
      if (kind === 'http') {
        await expect(response).rejects.toBeDefined();
      } else {
        expect((await response).data.code).toBe(401);
      }
      expect(adapter).toHaveBeenCalledTimes(1);
      expect(adapter.mock.calls[0][0].headers.get('Authorization')).toBe(
        'Bearer synthetic-share',
      );
      expect(member.getAuthorization()).toBe('synthetic-member');
      expect(login).not.toHaveBeenCalled();
    },
  );
});
