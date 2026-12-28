import {
  AdminConsoleRefusedEvent,
  announceAdminConsoleRefused,
  forgetWorkspaceLocation,
  readWorkspaceLocation,
  rememberWorkspaceLocation,
} from '../admin-console';

type Where = { pathname: string; search: string };

const OutsideTheApplication: Array<[string, Where]> = [
  ['an absolute address', { pathname: 'https://example.com/', search: '' }],
  ['a protocol-relative address', { pathname: '//example.com/', search: '' }],
  ['no path', { pathname: '', search: '?q=1' }],
];

describe('the way back from the administration console', () => {
  beforeEach(() => {
    sessionStorage.clear();
  });

  it('is the page the console was opened from, search included', () => {
    rememberWorkspaceLocation({
      pathname: '/dataset/dataset/kb-1',
      search: '?page=2',
    });

    expect(readWorkspaceLocation()).toBe('/dataset/dataset/kb-1?page=2');
  });

  it('is kept until the console is left', () => {
    rememberWorkspaceLocation({ pathname: '/agents', search: '' });
    expect(readWorkspaceLocation()).toBe('/agents');
    expect(readWorkspaceLocation()).toBe('/agents');

    forgetWorkspaceLocation();

    expect(readWorkspaceLocation()).toBeNull();
  });

  it.each(OutsideTheApplication)('never stores %s', (_, location) => {
    rememberWorkspaceLocation(location);

    expect(readWorkspaceLocation()).toBeNull();
  });

  it('ignores a stored value that is not a path of this application', () => {
    sessionStorage.setItem(
      'hanhai-mingwei.workspace-location',
      '//example.com/',
    );

    expect(readWorkspaceLocation()).toBeNull();
  });

  it('tells the console when an administration request was refused', () => {
    const listener = jest.fn();
    window.addEventListener(AdminConsoleRefusedEvent, listener);

    announceAdminConsoleRefused();

    expect(listener).toHaveBeenCalledTimes(1);
    window.removeEventListener(AdminConsoleRefusedEvent, listener);
  });
});
