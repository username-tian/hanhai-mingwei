import notification from '@/utils/notification';

jest.mock('@/utils/notification', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));

const mockError = notification.error as jest.Mock;
const LeftInFlight = '/api/v1/datasets/team-a';
const SentAfterwards = '/api/v1/datasets/team-b';

type RequestModule = typeof import('../next-request');

/**
 * Loads the request instance over a transport that answers at once, except
 * for the request left in flight: it settles only when it is aborted, the way
 * a browser transport does. `taken` tells when that request is on its way.
 */
function loadRequest() {
  let mod!: RequestModule;
  let markTaken!: () => void;
  const taken = new Promise<void>((resolve) => {
    markTaken = resolve;
  });
  // The isolated registry gets its own copy of axios, so the transport is
  // replaced on that copy, before the request instance is built from it.
  jest.isolateModules(() => {
    const axios = jest.requireActual('axios');
    const answer = (config: any) =>
      Promise.resolve({
        data: { code: 0, data: { name: 'answered' } },
        status: 200,
        statusText: 'OK',
        headers: {},
        config,
      });
    const hangUntilAborted = (config: any) =>
      new Promise((_, reject) => {
        markTaken();
        config.signal.addEventListener('abort', () => {
          reject(new axios.CanceledError('canceled', config));
        });
      });
    axios.defaults.adapter = (config: any) =>
      config.url === LeftInFlight ? hangUntilAborted(config) : answer(config);
    mod = jest.requireActual('../next-request');
  });
  return { ...mod, taken };
}

describe('workspace scope of requests', () => {
  beforeEach(() => {
    mockError.mockReset();
  });

  it('cancels what is in flight when the scope ends and lets what follows through', async () => {
    const { default: request, abortPendingRequests, taken } = loadRequest();
    const inFlight = request({ url: LeftInFlight });
    const outcome = inFlight.catch((error: { code?: string }) => error.code);
    await taken;

    abortPendingRequests();

    await expect(outcome).resolves.toBe('ERR_CANCELED');
    const sentAfterwards = await request({ url: SentAfterwards });
    expect(sentAfterwards.data.code).toBe(0);
    expect(sentAfterwards.data.data.name).toBe('answered');
    // A cancelled request is no failure of the server and raises no alarm.
    expect(mockError).not.toHaveBeenCalled();
  });

  it('keeps a request of the scope in flight while no scope ends', async () => {
    const { default: request, taken } = loadRequest();
    const settled = jest.fn();
    request({ url: LeftInFlight }).then(settled, settled);
    await taken;
    await Promise.resolve();

    expect(settled).not.toHaveBeenCalled();
  });
});
