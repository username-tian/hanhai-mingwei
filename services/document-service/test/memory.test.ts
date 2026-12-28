/**
 * Memory figures are read from the process table and summed by this module
 * alone. A figure that left out the root process or summed a neighbour's
 * processes would look plausible and be wrong, so the summing is checked on a
 * table written here.
 */
import { describe, expect, it } from 'vitest';
import { treeMemory, treePids, windowsProcessRows, WINDOWS_PROCESS_QUERY } from '../src/browser/memory.js';

describe('process tree memory', () => {
  const table = [
    { pid: 10, ppid: 1, rss: 100, private: 50 },
    { pid: 11, ppid: 10, rss: 200, private: 0 },
    { pid: 12, ppid: 11, rss: 300, private: 10 },
    { pid: 13, ppid: 1, rss: 400, private: 400 },
  ];

  it('a tree is its root and everything below it, to any depth, and nothing else', () => {
    expect(treeMemory(table, 10)).toEqual({ rss: 600, private: 260, processes: 3 });
    expect(treeMemory(table, 11)).toEqual({ rss: 500, private: 210, processes: 2 });
    expect(treeMemory(table, 13)).toEqual({ rss: 400, private: 400, processes: 1 });
  });

  it('a process without a private figure counts its resident set as private', () => {
    // Root 11 holds no private figure (200), its child 12 holds 10.
    expect(treeMemory(table, 11)?.private).toBe(210);
  });

  it('the ids of a tree start with its root; a parent listed as its own descendant does not loop the walk', () => {
    expect(treePids(table, 10)).toEqual([10, 11, 12]);
    expect(treePids(table, 13)).toEqual([13]);
    const ring = [
      { pid: 1, ppid: 2, rss: 0, private: 0 },
      { pid: 2, ppid: 1, rss: 0, private: 0 },
      { pid: 3, ppid: 0, rss: 0, private: 0 },
    ];
    expect(treePids(ring, 1)).toEqual([1, 2]);
  });

  it('a root that has ended is not a tree', () => {
    expect(treeMemory(table, 99)).toBeNull();
    expect(treeMemory([], 10)).toBeNull();
  });

  it('Windows rows come as one object or as an array, and a row without an id is dropped', () => {
    expect(windowsProcessRows([{ ProcessId: 5, ParentProcessId: 1, WorkingSetSize: 1024, PrivatePageCount: 256 }, { ProcessId: null, ParentProcessId: 1, WorkingSetSize: 8 }])).toEqual([
      { pid: 5, ppid: 1, rss: 1024, private: 256 },
    ]);
    // Numbers arrive as numbers or as text; a process whose memory cannot be read has null there.
    expect(windowsProcessRows({ ProcessId: '7', ParentProcessId: '1', WorkingSetSize: '8', PrivatePageCount: null })).toEqual([{ pid: 7, ppid: 1, rss: 8, private: 0 }]);
  });

  it('the Windows query names exactly the columns the reader expects', () => {
    const columns = [...WINDOWS_PROCESS_QUERY.matchAll(/[A-Z][A-Za-z]+/g)].map((match) => match[0]);
    expect(columns.slice(-4)).toEqual(['ProcessId', 'ParentProcessId', 'WorkingSetSize', 'PrivatePageCount']);
  });
});
