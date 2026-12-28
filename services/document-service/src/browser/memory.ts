/**
 * Memory of a process tree, for capacity planning and for `/stats`.
 * Windows: CIM query (working set and private/committed bytes).
 * Linux: /proc (resident and private pages from the status file).
 *
 * A tree is the root process and everything it started. Reading the process
 * table, turning it into rows and summing a subtree are three separate steps,
 * which lets `scripts/bench.mjs` sample continuously from one Windows query it
 * keeps open instead of starting a query (about a second) per sample.
 *
 * The resident sets of the processes of a tree add up to more than the tree
 * really uses: every browser process maps the same browser program, and those
 * pages are counted once per process. The private figure is what the tree has
 * to itself; on Linux the container's control group is the third figure, the
 * one a memory limit acts on.
 */
import { execFile } from 'node:child_process';
import { readFileSync, readdirSync } from 'node:fs';
import { promisify } from 'node:util';

const execFileP = promisify(execFile);

export interface TreeMemory {
  /** Sum of the resident sets of the whole tree, the root included: bytes. Shared pages are counted once per process. */
  rss: number;
  /** Private (committed) memory of the whole tree, bytes; equals `rss` where not reported. */
  private: number;
  processes: number;
}

/** One process of the table, whichever platform it was read on. */
export interface ProcessRow {
  pid: number;
  ppid: number;
  rss: number;
  private: number;
}

/** The whole Windows process table as objects: id, parent id, working set, private bytes. */
export const WINDOWS_PROCESS_QUERY = 'Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId,WorkingSetSize,PrivatePageCount';

const WINDOWS_TIMEOUT_MS = 20_000;

/** The rows of the Windows query, as this module names them. Accepts one object or the array. */
export function windowsProcessRows(table: unknown): ProcessRow[] {
  const list = Array.isArray(table) ? table : [table];
  return list
    .map((row) => ({
      pid: Number((row as { ProcessId?: number }).ProcessId),
      ppid: Number((row as { ParentProcessId?: number }).ParentProcessId),
      rss: Number((row as { WorkingSetSize?: number }).WorkingSetSize ?? 0),
      private: Number((row as { PrivatePageCount?: unknown }).PrivatePageCount ?? 0),
    }))
    .filter((row) => Number.isFinite(row.pid) && row.pid > 0);
}

const windowsRows = async (): Promise<ProcessRow[]> => {
  const { stdout } = await execFileP('powershell', ['-NoProfile', '-NonInteractive', '-Command', `${WINDOWS_PROCESS_QUERY} | ConvertTo-Json -Compress`], {
    maxBuffer: 64 * 1024 * 1024,
    windowsHide: true,
    timeout: WINDOWS_TIMEOUT_MS,
  });
  return windowsProcessRows(JSON.parse(stdout.length ? stdout : '[]'));
};

const linuxRows = (): ProcessRow[] => {
  const rows: ProcessRow[] = [];
  for (const entry of readdirSync('/proc')) {
    if (!/^\d+$/.test(entry)) continue;
    try {
      const stat = readFileSync(`/proc/${entry}/stat`, 'utf8');
      const after = stat.slice(stat.lastIndexOf(')') + 2).split(' ');
      const status = readFileSync(`/proc/${entry}/status`, 'utf8');
      const pick = (key: string): number => {
        const match = new RegExp(`^${key}:\\s+(\\d+)`, 'm').exec(status);
        return match ? Number(match[1]) * 1024 : 0;
      };
      // Anonymous resident pages are the tree's private memory; file-backed pages are shared with other processes.
      rows.push({ pid: Number(entry), ppid: Number(after[1]), rss: pick('VmRSS'), private: pick('RssAnon') });
    } catch {
      // The process ended between listing and reading.
    }
  }
  return rows;
};

/** One snapshot of the process table. Null where the platform has no reader. */
export async function readProcessRows(): Promise<ProcessRow[] | null> {
  if (process.platform === 'win32') return windowsRows();
  if (process.platform === 'linux') return linuxRows();
  return null;
}

/** Ids of the processes of a tree, the root first; none when the root is not in the snapshot. */
export function treePids(rows: ProcessRow[], rootPid: number): number[] {
  const children = new Map<number, number[]>();
  for (const row of rows) {
    const list = children.get(row.ppid) ?? [];
    list.push(row.pid);
    children.set(row.ppid, list);
  }
  if (!rows.some((row) => row.pid === rootPid)) return [];
  const pids = [rootPid];
  // Ids already taken are not followed twice, so a parent listed as its own descendant cannot loop.
  for (let i = 0; i < pids.length; i++) {
    for (const pid of children.get(pids[i] ?? -1) ?? []) if (!pids.includes(pid)) pids.push(pid);
  }
  return pids;
}

/** Sums a process tree, the root included, over one snapshot of the process table. Null when the root has ended. */
export function treeMemory(rows: ProcessRow[], rootPid: number): TreeMemory | null {
  const pids = new Set(treePids(rows, rootPid));
  if (!pids.size) return null;
  const total = { rss: 0, private: 0 };
  for (const row of rows) {
    if (!pids.has(row.pid)) continue;
    total.rss += row.rss;
    total.private += row.private || row.rss;
  }
  return { ...total, processes: pids.size };
}

/** Memory of the process tree rooted at `rootPid`. Null when it cannot be measured. */
export async function processTreeMemory(rootPid: number): Promise<TreeMemory | null> {
  try {
    const rows = await readProcessRows();
    return rows ? treeMemory(rows, rootPid) : null;
  } catch {
    return null;
  }
}
