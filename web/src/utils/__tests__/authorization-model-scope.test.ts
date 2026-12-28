import storage, { adminStorage } from '../authorization-util';
import { clearLlmCache, setCachedLlmList } from '../llm-cache';
import { addTenantParams } from '../llm-util';

const login = (account: string) =>
  storage.saveLoginCredentials({
    authorization: account,
    token: '',
    userInfo: '{}',
  });

const selection = { llm_id: 'shared-chat@Local' };
const requestBody = () => addTenantParams(selection, '/api/v1/users/me/models');

describe('model lookup across user sessions', () => {
  beforeEach(() => {
    login('test-owner');
    setCachedLlmList(
      { Local: { llm: [{ name: 'shared-chat', id: 'old-team-model' }] } },
      'test-owner',
    );
    expect(requestBody()).toEqual({
      ...selection,
      tenant_llm_id: 'old-team-model',
    });
  });

  afterEach(() => {
    clearLlmCache();
    storage.removeAll();
  });

  it('does not carry an owner model ID across logout and member login', () => {
    storage.removeAll();
    expect(requestBody()).toEqual(selection);
    login('test-member');
    expect(requestBody()).toEqual(selection);
  });

  it('does not reuse a cached model after login replaces a session', () => {
    login('test-member');
    expect(requestBody()).toEqual(selection);
  });

  it.each([true, false])(
    'accepts a model list only for the session that requested it (changed: %s)',
    async (changed) => {
      clearLlmCache();
      const adapter = jest.fn(async (config) => {
        if (changed) login('test-member');
        return {
          config,
          status: 200,
          data: {
            code: 0,
            data: {
              Local: { llm: [{ name: 'shared-chat', id: 'delayed-model' }] },
            },
          },
        };
      });
      let request!: typeof import('../next-request').default;
      jest.isolateModules(() => {
        jest.requireActual('axios').defaults.adapter = adapter;
        request = jest.requireActual('../next-request').default;
      });
      await request.get('/v1/llm/my_llms');
      expect(adapter).toHaveBeenCalledTimes(1);
      expect(requestBody()).toEqual(
        changed ? selection : { ...selection, tenant_llm_id: 'delayed-model' },
      );
    },
  );

  it('clears model IDs when a different team session is stored', () => {
    storage.setAuthorization('test-next-team');
    expect(requestBody()).toEqual(selection);
  });

  it('keeps the active user lookup when only the separate admin login ends', () => {
    adminStorage.removeAll();
    expect(requestBody().tenant_llm_id).toBe('old-team-model');
  });
});
