import {
  InitialUsageFilters,
  MaxUsageReportDays,
  buildCsv,
  buildUsageCsv,
  buildUsageQueryParams,
  daySpan,
  formatElapsed,
  isNumericColumn,
  sortUsageRows,
  usageColumns,
  usageCsvFilename,
  usageRowCells,
  usageRowKey,
  validateUsageFilters,
} from '../usage-report-utils';

const Row = (
  overrides: Partial<AdminService.ModelUsageGroup>,
): AdminService.ModelUsageGroup => ({
  calls: 0,
  succeeded_calls: 0,
  polls: 0,
  prompt_tokens: 0,
  completion_tokens: 0,
  total_tokens: 0,
  elapsed_ms: 0,
  ...overrides,
});

describe('usage query building', () => {
  it('asks for no filter when every filter is empty', () => {
    expect(buildUsageQueryParams(InitialUsageFilters)).toEqual({
      group_by: 'day',
    });
  });

  it('sends the filters that are filled in, trimmed, with their snake_case names', () => {
    expect(
      buildUsageQueryParams({
        from: '2026-12-01',
        to: '2026-12-10',
        tenantId: ' team-1 ',
        userId: 'user-9',
        modelId: '  ',
        groupBy: 'model',
      }),
    ).toEqual({
      from: '2026-12-01',
      to: '2026-12-10',
      tenant_id: 'team-1',
      user_id: 'user-9',
      model_id: undefined,
      group_by: 'model',
    });
  });

  it('keeps the grouping of the filters', () => {
    for (const groupBy of [
      'day',
      'team',
      'user',
      'model',
      'provider',
      'type',
    ] as const) {
      expect(
        buildUsageQueryParams({ ...InitialUsageFilters, groupBy }).group_by,
      ).toBe(groupBy);
    }
  });
});

describe('usage filter validation', () => {
  it('leaves an open range to the server', () => {
    for (const range of [
      { from: '', to: '' },
      { from: '2026-12-01', to: '' },
      { from: '', to: '2026-12-01' },
      { from: '2026-12-01', to: '2026-12-01' },
    ]) {
      expect(validateUsageFilters(range)).toBeUndefined();
    }
  });

  it('refuses a range that ends before it starts', () => {
    expect(validateUsageFilters({ from: '2026-12-02', to: '2026-12-01' })).toBe(
      'fromAfterTo',
    );
  });

  it(`refuses more than ${MaxUsageReportDays} days and keeps exactly that many`, () => {
    // 2025-12-31 to 2027-01-01 is 367 days long, 2026-01-01 to 2027-01-01 is 366.
    expect(validateUsageFilters({ from: '2025-12-31', to: '2027-01-01' })).toBe(
      'rangeTooLong',
    );
    expect(
      validateUsageFilters({ from: '2026-01-01', to: '2027-01-01' }),
    ).toBeUndefined();
  });

  it('refuses a day that is not written YYYY-MM-DD', () => {
    expect(validateUsageFilters({ from: '2026/12/01', to: '' })).toBe(
      'badDate',
    );
    expect(validateUsageFilters({ from: '', to: '12-01-2026' })).toBe(
      'badDate',
    );
  });
});

describe('daySpan', () => {
  it('counts both ends of a range', () => {
    expect(daySpan('2026-12-01', '2026-12-01')).toBe(1);
    expect(daySpan('2026-12-01', '2026-12-31')).toBe(31);
    expect(daySpan('2026-12-31', '2027-01-01')).toBe(2);
    expect(daySpan('2024-02-28', '2024-03-01')).toBe(3);
  });
});

describe('usage columns', () => {
  it('lists the columns of each grouping, its keys first', () => {
    expect(usageColumns('day')).toEqual([
      'day',
      'calls',
      'succeeded_calls',
      'polls',
      'prompt_tokens',
      'completion_tokens',
      'total_tokens',
      'elapsed_ms',
    ]);
    expect(usageColumns('user').slice(0, 2)).toEqual(['tenant_id', 'user_id']);
    expect(usageColumns('model').slice(0, 2)).toEqual([
      'model_name',
      'provider_name',
    ]);
  });

  it('tells the number columns from the key columns', () => {
    expect(isNumericColumn('total_tokens')).toBe(true);
    expect(isNumericColumn('total_tokens' as 'day')).toBe(true);
    expect(isNumericColumn('model_name')).toBe(false);
  });
});

describe('usage row cells', () => {
  it('gives a model by its name, or by its id when it has none', () => {
    const cells = usageRowCells(
      Row({ model_id: 'm1', model_name: 'GPT' }),
      'model',
    );
    expect(cells.slice(0, 2)).toEqual(['GPT', '']);
    expect(usageRowCells(Row({ model_id: 'm1' }), 'model')[0]).toBe('m1');
    expect(usageRowCells(Row({}), 'model')[0]).toBe('');
  });

  it('reads the day of the server calendar the date is written in', () => {
    const cells = usageRowCells(
      Row({ day: '2026-12-02T00:00:00+08:00' }),
      'day',
    );
    expect(cells[0]).toBe('2026-12-02');
  });

  it('counts a missing number as zero', () => {
    expect(usageRowCells(Row({ calls: 3 }), 'provider').slice(1)).toEqual([
      3, 0, 0, 0, 0, 0, 0,
    ]);
  });
});

describe('usage row keys', () => {
  it('tells two models of one name apart by their id', () => {
    const first = Row({ model_id: 'm1', model_name: 'GPT' });
    const second = Row({ model_id: 'm2', model_name: 'GPT' });
    expect(usageRowKey(first, 'model')).not.toBe(usageRowKey(second, 'model'));
  });

  it('names a user by their team as well', () => {
    expect(
      usageRowKey(Row({ tenant_id: 't1', user_id: 'u1' }), 'user'),
    ).not.toBe(usageRowKey(Row({ tenant_id: 't2', user_id: 'u1' }), 'user'));
  });
});

describe('usage sorting', () => {
  const rows = [
    Row({ tenant_id: 'a', calls: 2, total_tokens: 30 }),
    Row({ tenant_id: 'b', calls: 9, total_tokens: 10 }),
    Row({ tenant_id: 'c', calls: 9, total_tokens: 20 }),
    Row({ tenant_id: 'd', calls: undefined, total_tokens: 5 }),
  ];

  it('puts the largest first, keeping ties in the server order', () => {
    expect(
      sortUsageRows(rows, { column: 'calls', descending: true }).map(
        (row) => row.tenant_id,
      ),
    ).toEqual(['b', 'c', 'a', 'd']);
  });

  it('puts the smallest first when ascending', () => {
    expect(
      sortUsageRows(rows, { column: 'total_tokens', descending: false }).map(
        (row) => row.tenant_id,
      ),
    ).toEqual(['d', 'b', 'c', 'a']);
  });

  it('leaves the report as it came', () => {
    sortUsageRows(rows, { column: 'calls', descending: false });
    expect(rows.map((row) => row.tenant_id)).toEqual(['a', 'b', 'c', 'd']);
  });
});

describe('formatElapsed', () => {
  it('reads milliseconds up to a second and seconds beyond', () => {
    expect(formatElapsed(undefined)).toBe('0 ms');
    expect(formatElapsed(999)).toBe('999 ms');
    expect(formatElapsed(1000)).toBe('1.0 s');
    expect(formatElapsed(61500)).toBe('61.5 s');
  });
});

describe('CSV export', () => {
  const label = (column: string) => `label:${column}`;

  const report: AdminService.ModelUsageReport = {
    group_by: 'model',
    from: '2026-12-01T00:00:00+08:00',
    to: '2026-12-03T00:00:00+08:00',
    rows: [
      Row({
        model_id: 'm1',
        model_name: 'gpt-4o',
        provider_name: 'OpenAI',
        calls: 2,
        total_tokens: 30,
      }),
      Row({
        model_id: 'm2',
        model_name: 'a,b "q"',
        provider_name: 'X',
        polls: 4,
      }),
    ],
    total: Row({}) as AdminService.ModelUsageTotals,
  };

  it('quotes a cell that would read as more than one', () => {
    const csv = buildCsv(
      ['name', 'note'],
      [
        ['a,b', 'say "hi"'],
        ['x', 'line\nbreak'],
      ],
    );
    expect(csv).toBe(
      '\uFEFFname,note\r\n"a,b","say ""hi"""\r\nx,"line\nbreak"',
    );
  });

  it('starts with the byte order mark and ends lines with CRLF', () => {
    const csv = buildUsageCsv(report, label);
    expect(csv.startsWith('\uFEFF')).toBe(true);
    expect(csv).not.toMatch(/[^\r]\n/);
  });

  it('carries the grouping columns under the given labels, then the numbers', () => {
    const [header, firstRow] = buildUsageCsv(report, label)
      .slice(1)
      .split('\r\n');
    expect(header).toBe(
      [
        'model_name',
        'provider_name',
        'calls',
        'succeeded_calls',
        'polls',
        'prompt_tokens',
        'completion_tokens',
        'total_tokens',
        'elapsed_ms',
      ]
        .map(label)
        .join(','),
    );
    expect(firstRow).toBe('gpt-4o,OpenAI,2,0,0,0,0,30,0');
  });

  it('escapes what the server returned', () => {
    expect(buildUsageCsv(report, label)).toContain(
      '"a,b ""q""",X,0,0,4,0,0,0,0',
    );
  });

  it('exports no rows but the header when the report is empty', () => {
    expect(
      buildUsageCsv({ ...report, rows: [] }, label).split('\r\n'),
    ).toHaveLength(1);
  });

  it('names the file after the days and the grouping', () => {
    expect(usageCsvFilename(report)).toBe(
      'model-usage-2026-12-01_2026-12-03-by-model.csv',
    );
  });
});
