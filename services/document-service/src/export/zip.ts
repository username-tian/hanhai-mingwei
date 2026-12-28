/**
 * ZIP writer for render results. Entry names are fixed by this service (never
 * taken from caller input), manifest first, already-compressed files stored.
 */
import { strToU8, zipSync } from 'fflate';

export interface ZipEntry {
  path: string;
  data: Uint8Array;
}

export function buildZip(entries: ZipEntry[]): Uint8Array {
  const files: Record<string, [Uint8Array, { level: 0 | 6 }]> = {};
  for (const entry of entries) {
    if (entry.path.includes('..') || entry.path.startsWith('/')) throw new Error(`refusing unsafe zip path: ${entry.path}`);
    files[entry.path] = [entry.data, { level: /\.json$/.test(entry.path) ? 6 : 0 }];
  }
  return zipSync(files);
}

export const jsonBytes = (value: unknown): Uint8Array => strToU8(`${JSON.stringify(value, null, 2)}\n`);
