import { isAgentRequestKey } from '@/utils/agent-request-key';
import { getAuthorization } from '@/utils/authorization-util';

const Pending = 'hh.shared.pending.v1';
const Lifetime = 10 * 60 * 1000;

type Ticket = {
  signature: string;
  key: string;
  session?: string;
  expires: number;
};

function readTicket(): Ticket | undefined {
  try {
    const item = JSON.parse(sessionStorage.getItem(Pending) || 'null');
    if (
      item &&
      isAgentRequestKey(item.key) &&
      (item.session === undefined || isAgentRequestKey(item.session)) &&
      typeof item.signature === 'string' &&
      Number.isSafeInteger(item.expires) &&
      item.expires > Date.now() &&
      item.expires <= Date.now() + Lifetime
    )
      return item;
    if (item) sessionStorage.removeItem(Pending);
  } catch {
    // An embedded browser may disallow storage.
  }
}

export function forgetSharedTurn(key?: string) {
  try {
    if (!key || readTicket()?.key === key) sessionStorage.removeItem(Pending);
  } catch {
    // Recovery is optional.
  }
}

// One uncertain text turn per tab. Never auto-send anything on load. An
// explicit re-entry must match the original scope, parameters and question.
// Store neither the share URL, credentials, prompt nor uploaded resources.
export async function nameSharedTurn(
  url: string,
  params: Record<string, unknown>,
  canResume: boolean,
  active: () => boolean,
): Promise<Ticket | undefined> {
  try {
    const key = params.request_key;
    if (
      typeof key !== 'string' ||
      !isAgentRequestKey(key) ||
      !params.query ||
      (Array.isArray(params.files) && params.files.length) ||
      !globalThis.crypto?.subtle
    ) {
      forgetSharedTurn();
      return;
    }
    const auth = getAuthorization();
    const scope = JSON.stringify([
      url,
      auth,
      params.query,
      params.inputs,
      params.release,
      params.user_id,
    ]);
    const hash = await crypto.subtle.digest(
      'SHA-256',
      new TextEncoder().encode(scope),
    );
    if (!active() || getAuthorization() !== auth) return;
    const signature = Array.from(new Uint8Array(hash), (n) =>
      n.toString(16).padStart(2, '0'),
    ).join('');
    const old = canResume ? readTicket() : undefined;
    const session =
      typeof params.session_id === 'string' ? params.session_id : undefined;
    const ticket =
      old?.signature === signature && (!session || session === old.session)
        ? old
        : { signature, key, session, expires: Date.now() + Lifetime };
    sessionStorage.setItem(Pending, JSON.stringify(ticket));
    return ticket;
  } catch {
    // Restricted storage and insecure LAN contexts keep in-memory retry only.
    return;
  }
}
