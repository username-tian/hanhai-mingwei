import { webcrypto } from 'node:crypto';
import { forgetSharedTurn, nameSharedTurn } from './shared-retry';

let mockIdentity = 'synthetic-user-A';
jest.mock('@/utils/authorization-util', () => ({
  getAuthorization: () => mockIdentity,
}));

const Url = '/api/v1/agentbots/synthetic-sharing-code/completions';
const First = {
  request_key: 'first-request-123',
  query: 'sensitive draft',
  session_id: 'session-123',
};
const Next = { request_key: 'another-request-456', query: First.query };
const active = () => true;
const OriginalCrypto = Object.getOwnPropertyDescriptor(globalThis, 'crypto');

describe('retrying an uncertain shared turn across a reload', () => {
  beforeEach(() => {
    Object.defineProperty(globalThis, 'crypto', {
      configurable: true,
      value: webcrypto,
    });
    mockIdentity = 'synthetic-user-A';
    sessionStorage.clear();
  });
  afterEach(() => {
    sessionStorage.clear();
    jest.restoreAllMocks();
    if (OriginalCrypto)
      Object.defineProperty(globalThis, 'crypto', OriginalCrypto);
  });

  it('restores only the pending identity, then forgets it after acknowledgement', async () => {
    await nameSharedTurn(Url, First, false, active);
    const stored = JSON.stringify({ ...sessionStorage });
    for (const value of [mockIdentity, 'synthetic-sharing-code', First.query])
      expect(stored).not.toContain(value);
    expect(await nameSharedTurn(Url, Next, true, active)).toMatchObject({
      key: First.request_key,
      session: First.session_id,
    });
    forgetSharedTurn(First.request_key);
    expect(await nameSharedTurn(Url, Next, true, active)).toMatchObject({
      key: Next.request_key,
    });
  });

  it.each([
    'identity',
    'question',
    'route',
    'release',
    'expiry',
    'new tab',
    'inputs',
    'session',
  ])('does not continue on changed %s', async (change) => {
    await nameSharedTurn(Url, First, false, active);
    if (change === 'identity') mockIdentity = 'synthetic-user-B';
    if (change === 'expiry')
      jest.spyOn(Date, 'now').mockReturnValue(Date.now() + 600001);
    const retry = await nameSharedTurn(
      change === 'route' ? Url + '-other' : Url,
      {
        ...Next,
        ...(change === 'question' && { query: 'other' }),
        ...(change === 'release' && { release: true }),
        ...(change === 'inputs' && { inputs: { project: 'team-B' } }),
        ...(change === 'session' && { session_id: 'session-234' }),
      },
      change !== 'new tab',
      active,
    );
    expect(retry?.key).toBe(Next.request_key);
    expect(retry?.session).not.toBe(First.session_id);
  });

  it('does not persist uploads or resurrect a reset in the middle of hashing', async () => {
    expect(
      await nameSharedTurn(
        Url,
        { ...First, files: [{ id: 'attachment' }] },
        false,
        active,
      ),
    ).toBeUndefined();
    expect(await nameSharedTurn(Url, First, true, () => false)).toBeUndefined();
    expect(sessionStorage.length).toBe(0);
  });

  it('degrades to memory-only when storage is blocked', async () => {
    jest.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('disabled');
    });
    expect(await nameSharedTurn(Url, First, false, active)).toBeUndefined();
  });
});
