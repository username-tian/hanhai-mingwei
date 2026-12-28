#!/usr/bin/env node
/**
 * Benchmark of the real service, measured the way a caller sees it.
 *
 * Starts `dist/index.js` on a free port, composes a slide deck and a document
 * through /v1/compose, renders each through /v1/render and reports wall time,
 * the service's own phase times, and the memory of the service's process tree
 * (the Node process and the browser it launched).
 *
 *   npm run bench                                  # ten-page deck and ten-page document, five warm runs each
 *   node scripts/bench.mjs --runs=10 --pages=12 --only=slides --json
 *   node scripts/bench.mjs --processes             # also lists, at each peak, which process held what
 *   node scripts/bench.mjs --parallel=2            # also sends two full renders at once, as MAX_CONCURRENCY=2 allows
 *
 * Memory is sampled while the jobs run: every 50 ms from /proc on Linux, and on
 * Windows by one process query kept open (about two to three samples a second,
 * so a peak there is the largest sample that overlaps a job and can be a little low).
 *
 * Nothing is installed or downloaded. The access token is generated for this
 * run, handed to the service in its environment and never printed.
 */
import { execFile, spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { cpus, release, tmpdir } from 'node:os';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { setTimeout as sleep } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { crc32, deflateSync } from 'node:zlib';
import { strFromU8, unzipSync } from 'fflate';
import { readProcessRows, treeMemory, windowsProcessRows, WINDOWS_PROCESS_QUERY } from '../dist/browser/memory.js';

const execFileP = promisify(execFile);
const ROOT = fileURLToPath(new URL('..', import.meta.url));
const ENTRY = join(ROOT, 'dist', 'index.js');
const WINDOWS = process.platform === 'win32';
const MB = 1024 * 1024;
/** The browser is dropped this many seconds after a job; short here so the first job after an idle period can be measured. */
const IDLE_STOP_SECONDS = 3;

// ---- arguments ----------------------------------------------------------------------------------

const options = new Map(
  process.argv.slice(2).map((arg) => {
    const at = arg.indexOf('=');
    return at < 0 ? [arg.replace(/^--/, ''), ''] : [arg.slice(2, at), arg.slice(at + 1)];
  }),
);
const whole = (name, fallback) => {
  const raw = options.get(name);
  if (raw === undefined) return fallback;
  const value = Number(raw);
  if (!Number.isInteger(value) || value < 1) throw new Error(`--${name}=N expects a positive integer`);
  return value;
};
const RUNS = whole('runs', 5);
/** Jobs to send at the same time after the single-job runs; 1 skips that part. */
const PARALLEL = whole('parallel', 1);
const PAGES = whole('pages', 10);
const JSON_OUT = options.has('json');
/** List the processes at each peak, with what each one is. */
const SHOW_PROCESSES = options.has('processes');
const ONLY = options.get('only') ?? 'all';
if (!['all', 'slides', 'document'].includes(ONLY)) throw new Error('--only expects slides, document or nothing');
if (PAGES < 4) throw new Error('--pages must be at least 4: every deck has a cover and a contents page');

// ---- pictures -----------------------------------------------------------------------------------

const u32 = (value) => {
  const bytes = Buffer.alloc(4);
  bytes.writeUInt32BE(value >>> 0);
  return bytes;
};
const chunk = (type, data) => {
  const named = Buffer.concat([Buffer.from(type, 'ascii'), data]);
  return Buffer.concat([u32(data.length), named, u32(crc32(named))]);
};

/** A picture of the given size, drawn here: three panels with a diagonal hatch, so that decoding it costs what a figure costs. */
function picture(width, height) {
  const stride = width * 3 + 1;
  const raw = Buffer.alloc(stride * height);
  const panels = [
    [30, 64, 138],
    [214, 232, 253],
    [236, 200, 120],
  ];
  for (let y = 0; y < height; y++) {
    raw[y * stride] = 0;
    for (let x = 0; x < width; x++) {
      const panel = panels[Math.min(panels.length - 1, Math.floor((x / width) * panels.length))];
      const shade = ((x + y) % 24 < 4 ? -28 : 0) + Math.round((y / height) * 24);
      for (let c = 0; c < 3; c++) raw[y * stride + 1 + x * 3 + c] = Math.max(0, Math.min(255, panel[c] + shade));
    }
  }
  const png = Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    chunk('IHDR', Buffer.concat([u32(width), u32(height), Buffer.from([8, 2, 0, 0, 0])])),
    chunk('IDAT', deflateSync(raw, { level: 6 })),
    chunk('IEND', Buffer.alloc(0)),
  ]);
  return `data:image/png;base64,${png.toString('base64')}`;
}

// ---- content, within the limits the prompt sets ---------------------------------------------------

/** A deck whose first page is the cover; compose adds the contents page, so `pages - 2` content pages follow. */
const slideDeck = (pages) => {
  const content = [
    {
      title: '为什么要建企业知识库', kicker: '01 背景',
      bullets: [
        '文档散落在各业务系统，查找平均要十余分钟',
        '新员工上手慢，经验依赖老员工口口相传',
        '制度更新后旧版本仍在流转，版本难统一',
        '重复问答多，业务骨干疲于应对',
        '缺少统一入口，移动端几乎无法使用',
      ],
      callout: '知识找不到、用不上，是试点要解决的核心问题',
    },
    {
      title: '试点前后的变化', kicker: '02 对比',
      columns: [
        { heading: '试点前', points: ['查找靠问人和翻目录', '制度版本新旧混杂', '问答沉淀在个人手里'] },
        { heading: '试点后', points: ['一个入口全文检索', '发布即生效，旧版自动归档', '问答带出处，可以复用'] },
      ],
    },
    {
      title: '各部门接入情况', kicker: '03 范围',
      table: {
        header: ['部门', '接入文档', '活跃用户', '问答次数', '满意度'],
        rows: [
          ['办公室', '1,240', '86', '3,420', '96%'],
          ['财务部', '860', '54', '1,980', '94%'],
          ['人力资源部', '1,020', '67', '2,540', '95%'],
          ['生产管理部', '2,310', '142', '5,860', '97%'],
          ['市场营销部', '690', '48', '1,620', '92%'],
          ['技术研发部', '1,580', '113', '4,270', '96%'],
        ],
      },
    },
    {
      title: '月度问答次数', kicker: '04 增长',
      chart: { items: [{ label: '8月', value: 1240 }, { label: '9月', value: 2380 }, { label: '10月', value: 4160 }, { label: '11月', value: 5870 }, { label: '12月', value: 7620 }] },
      callout: '四个月增长五倍，十一月生产管理部接入后增速最快',
    },
    {
      title: '关键指标', kicker: '05 成果',
      stats: [
        { value: '97.2%', label: '回答带出处', note: '较试点之初提高 21 个百分点' },
        { value: '40分钟', label: '平均查找耗时', note: '试点前' },
        { value: '1分钟', label: '平均查找耗时', note: '试点后' },
        { value: '1286人', label: '月活跃用户', note: '增长 5 倍' },
      ],
    },
    {
      title: '平台架构', kicker: '06 方案',
      image: picture(960, 600),
      bullets: ['左侧为知识接入层，右侧为应用层', '检索服务与问答服务可以独立扩容', '全程留痕，可按部门审计'],
    },
    {
      title: '试点中的经验与问题', kicker: '07 反思',
      bullets: [
        '先接入高频制度与手册，见效最快',
        '需要各部门指定一名知识管理员',
        '扫描件的复杂表格识别仍不准确',
        '少数回答缺少出处，需要规则兜底',
        '移动端首屏加载偏慢，有待优化',
      ],
    },
    {
      title: '下一步推广计划', kicker: '08 计划',
      table: {
        header: ['阶段', '时间', '范围', '重点', '负责人'],
        rows: [
          ['第一阶段', '一月', '三个部门', '复杂表格识别', '技术研发部'],
          ['第二阶段', '二月', '全单位', '移动端检索', '信息中心'],
          ['第三阶段', '三月', '全单位', '使用情况考核', '办公室'],
        ],
      },
    },
    {
      title: '各部门问答次数', kicker: '09 分布',
      chart: { items: [{ label: '生产管理部', value: 5860 }, { label: '技术研发部', value: 4270 }, { label: '办公室', value: 3420 }, { label: '人力资源部', value: 2540 }, { label: '财务部', value: 1980 }] },
    },
    {
      title: '推广目标', kicker: '10 目标',
      stats: [
        { value: '6个', label: '业务部门', note: '全覆盖' },
        { value: '2倍', label: '接入文档总量', note: '较试点期末' },
        { value: '90%', label: '月活跃率', note: '目标值' },
      ],
    },
  ];
  const wanted = pages - 2;
  const slides = content.slice(0, wanted);
  for (let i = content.length; i < wanted; i++) {
    const base = content[i % content.length];
    slides.push({ ...base, title: `${base.title}（${Math.floor(i / content.length) + 1}）` });
  }
  return {
    theme: 'navy',
    slides: [
      { layout: 'cover', kicker: '试点汇报', title: '企业知识库平台三个月试点总结', lead: '从立项到全员推广的阶段性成果与下一步计划', meta: '信息中心 · 2026 年 12 月' },
      ...slides,
    ],
  };
};

const CLAUSES = [
  '试点期间，信息中心牵头完成了知识库平台的部署，并先后对接了办公自动化、制度管理和项目档案三个业务系统。',
  '一线人员普遍反映，过去需要向同事逐个打听的制度细节，现在输入几个关键词就能找到原文和出处。',
  '试点组为每个部门指定了一名知识管理员，负责本部门文档的整理、审核与发布，保证内容有人负责。',
  '平台上线后的第二个月，月活跃用户突破了八百人，累计问答次数较首月增长了两倍以上，覆盖六个业务部门。',
  '在数据安全方面，平台沿用了现有的账号体系与权限规则，部门之间的文档默认互相隔离，跨部门查阅需要审批。',
  '试点组每周汇总一次用户反馈，共收到有效意见一百二十余条，其中关于检索准确率和移动端体验的建议最多。',
  '针对扫描件中复杂表格识别不准的问题，项目组调整了切分策略，并补充了人工复核环节，使表格还原率明显提高。',
  '从各项指标看，知识库在降低重复问答、缩短新人上手周期方面效果明显，但在内容时效性上仍有提升空间。',
  '下一阶段，平台将推广到其余业务部门，预计接入文档总量再增加一倍，并逐步开放移动端的全文检索功能。',
  '为确保推广工作平稳推进，试点组建议将知识库的使用情况纳入部门年度考核，并建立定期通报机制。',
  '培训方面，平台提供了在线帮助和短视频教程，新用户平均只需十分钟就能完成首次检索和收藏操作。',
  '运维团队建立了监控与告警机制，对检索响应时间和问答成功率进行实时监测，异常情况可在十分钟内响应。',
  '综合来看，三个月的试点达到了预期目标，形成了可复制的实施方法，为后续在全单位推广奠定了坚实基础。',
];
const paragraph = (index) => [0, 1, 2, 3].map((k) => CLAUSES[(index * 5 + k * 3) % CLAUSES.length]).join('');

/** A report with `paragraphs` body paragraphs spread over four chapters, plus a list, two tables and a figure. */
const documentContent = (paragraphs) => {
  const chapters = ['一、试点背景与目标', '二、主要成果', '三、存在的问题', '四、下一步计划'];
  const per = chapters.map((_title, c) => Math.floor(paragraphs / chapters.length) + (c < paragraphs % chapters.length ? 1 : 0));
  const blocks = [];
  let written = 0;
  chapters.forEach((title, c) => {
    blocks.push({ type: 'h2', text: title });
    if (c === 0) {
      blocks.push(
        { type: 'h3', text: '（一）实施步骤' },
        { type: 'ol', items: ['梳理各部门文档现状与需求', '选定三个业务系统先行接入', '部署平台并完成权限配置', '组织培训并收集反馈', '按月评估指标并迭代'] },
      );
    }
    for (let i = 0; i < per[c]; i++) blocks.push({ type: 'p', text: paragraph(written++) });
    if (c === 1) {
      blocks.push(
        { type: 'h3', text: '（一）主要指标' },
        {
          type: 'table', caption: '表 1  试点前后主要指标对比',
          header: ['指标', '试点前', '试点后', '变化', '统计口径'],
          rows: [
            ['平均查找耗时', '40 分钟', '1 分钟', '下降 97.5%', '抽样问卷'],
            ['回答带出处比例', '76%', '97.2%', '提高 21 个百分点', '平台日志'],
            ['月活跃用户', '210 人', '1286 人', '增长 5 倍', '平台日志'],
            ['月问答次数', '1240 次', '7620 次', '增长 5 倍', '平台日志'],
            ['接入文档', '0.8 万份', '7700 份', '—', '平台日志'],
            ['表格还原率', '61%', '88%', '提高 27 个百分点', '抽样复核'],
            ['移动端活跃占比', '0', '34%', '—', '平台日志'],
            ['用户满意度', '—', '96%', '—', '抽样问卷'],
          ],
        },
        { type: 'image', src: picture(800, 320), caption: '图 1  月度活跃用户变化' },
      );
    }
    if (c === 2) {
      blocks.push(
        { type: 'ul', items: ['扫描件里的复杂表格识别不准确，仍需人工复核', '少数回答没有标注出处，需要规则兜底', '移动端首屏加载偏慢，弱网下尤其明显', '个别部门文档更新不及时，存在过期内容', '权限继承规则对普通用户不够直观'] },
        { type: 'quote', text: '以上问题已逐项明确责任人和完成时间，纳入下阶段重点工作跟踪。' },
      );
    }
    if (c === 3) {
      blocks.push({
        type: 'table', caption: '表 2  推广阶段安排',
        header: ['阶段', '时间', '范围', '重点'],
        rows: [
          ['第一阶段', '一月', '三个部门', '复杂表格识别'],
          ['第二阶段', '二月', '全单位', '移动端检索'],
          ['第三阶段', '三月', '全单位', '使用情况考核'],
        ],
      });
    }
  });
  return { title: '企业知识库平台三个月试点总结报告', subtitle: '内部资料', meta: '信息中心 · 2026 年 12 月', blocks };
};

// ---- the service --------------------------------------------------------------------------------

/** What the service is allowed to inherit: where to find a browser and how it may be launched on this machine, and a place to write. Its limits stay at their defaults. */
const SERVICE_ENV = () => {
  const names = ['PATH', 'SystemRoot', 'PROGRAMFILES', 'PROGRAMFILES(X86)', 'LOCALAPPDATA', 'HOME', 'XDG_CACHE_HOME'];
  const env = Object.fromEntries(names.map((name) => [name, process.env[name] ?? '']));
  for (const name of ['BROWSER_PATH', 'CHROMIUM_NO_SANDBOX']) if (process.env[name]) env[name] = process.env[name];
  return env;
};

const launchService = (env, token, scratch) => {
  const child = spawn(process.execPath, [ENTRY], {
    cwd: ROOT,
    env: { ...env, DOCUMENT_SERVICE_TOKEN: token, HOST: '127.0.0.1', PORT: '0', IDLE_STOP_SECONDS: String(IDLE_STOP_SECONDS), TMPDIR: scratch },
    stdio: ['ignore', 'pipe', 'pipe'],
    // On POSIX the service leads its own process group, so a signal reaches the browser it started as well.
    detached: !WINDOWS,
    windowsHide: true,
  });
  const events = [];
  let text = '';
  const exited = new Promise((resolve) => child.once('exit', (code, signal) => resolve({ code, signal })));
  for (const stream of [child.stdout, child.stderr]) {
    createInterface({ input: stream }).on('line', (line) => {
      if (!line.startsWith('{')) {
        text += `${line}\n`;
        return;
      }
      try {
        events.push(JSON.parse(line));
      } catch {
        text += `${line}\n`;
      }
    });
  }
  const listening = (async () => {
    const deadline = Date.now() + 40_000;
    for (;;) {
      const entry = events.find((event) => event.event === 'listening');
      if (entry) return entry;
      const done = await Promise.race([exited, sleep(50).then(() => null)]);
      if (done) throw new Error(`the service exited with code ${done.code} before it listened\n${text}`);
      if (Date.now() > deadline) throw new Error(`the service did not listen within 40 s\n${text}`);
    }
  })();
  return { child, events, exited, listening, text: () => text };
};

/** Ends the service and whatever it started. Only the process this bench launched, and the browser that process reported, are touched. */
const stopService = async (service, browserPid) => {
  const pid = service.child.pid;
  if (service.child.exitCode === null && pid !== undefined) {
    if (WINDOWS) {
      // Windows cannot hand a process without a console a terminating signal: the tree is ended by its ids.
      await execFileP('taskkill', ['/PID', String(pid), '/T', '/F'], { windowsHide: true, timeout: 30_000 }).catch(() => undefined);
    } else {
      try {
        process.kill(-pid, 'SIGTERM');
      } catch {
        // It ended in the meantime.
      }
    }
  }
  if (!(await Promise.race([service.exited, sleep(30_000).then(() => null)]))) {
    if (WINDOWS) service.child.kill();
    else if (pid !== undefined) {
      try {
        process.kill(-pid, 'SIGKILL');
      } catch {
        // Already gone.
      }
    }
    await Promise.race([service.exited, sleep(10_000)]);
  }
  if (browserPid !== null) {
    // A browser that outlived its service: its id was reported by that service while it ran.
    const rows = await readProcessRows().catch(() => null);
    if (rows?.some((row) => row.pid === browserPid)) {
      if (WINDOWS) await execFileP('taskkill', ['/PID', String(browserPid), '/T', '/F'], { windowsHide: true, timeout: 30_000 }).catch(() => undefined);
      else {
        try {
          process.kill(browserPid, 'SIGKILL');
        } catch {
          // Already gone.
        }
      }
    }
  }
};

// ---- memory sampling ----------------------------------------------------------------------------

/**
 * Records the service's process tree while it works. `start` and `end` of a
 * sample are when its snapshot was taken, in this process's clock. With `what`,
 * every sample also lists the processes of the tree, largest first.
 */
function startSampler(rootPid, what) {
  const samples = [];
  const record = (rows, start, end, table, container = 0) => {
    const tree = treeMemory(rows, rootPid);
    if (!tree) return;
    const service_rss = rows.find((row) => row.pid === rootPid)?.rss ?? 0;
    samples.push({ start, end, service_rss, ...tree, container, ...(what ? { detail: processesOf(rows, rootPid, (row) => what(row, table)) } : {}) });
  };
  let child = null;
  let running = true;
  if (WINDOWS) {
    // One query loop kept open: starting a query per sample costs more than a second each.
    const script = [
      "$ProgressPreference = 'SilentlyContinue'",
      "$ErrorActionPreference = 'Stop'",
      'for ($i = 0; $i -lt 1000000; $i++) {',
      '  $at = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()',
      `  $rows = @(${what ? `${WINDOWS_PROCESS_QUERY},Name,CommandLine` : WINDOWS_PROCESS_QUERY})`,
      '  @{ t = $at; d = ([DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds() - $at); r = $rows } | ConvertTo-Json -Compress -Depth 4 | ForEach-Object { [Console]::Out.WriteLine($_) }',
      '  [Console]::Out.Flush()',
      '  Start-Sleep -Milliseconds 40',
      '}',
    ].join('\n');
    child = spawn('powershell', ['-NoProfile', '-NonInteractive', '-EncodedCommand', Buffer.from(script, 'utf16le').toString('base64')], { stdio: ['ignore', 'pipe', 'ignore'], windowsHide: true });
    createInterface({ input: child.stdout }).on('line', (line) => {
      if (!line.startsWith('{')) return;
      try {
        const parsed = JSON.parse(line);
        const end = performance.now();
        const table = Array.isArray(parsed.r) ? parsed.r : [parsed.r];
        record(windowsProcessRows(table), end - Number(parsed.d), end, new Map(table.map((entry) => [Number(entry.ProcessId), entry])));
      } catch {
        // A line cut short when the sampler is stopped.
      }
    });
  } else {
    void (async () => {
      while (running) {
        const at = performance.now();
        const rows = await readProcessRows();
        if (rows) record(rows, at, performance.now(), undefined, cgroupUsage());
        await sleep(50);
      }
    })();
  }
  return {
    samples,
    /** Samples per second so far. */
    rate: () => {
      const first = samples[0];
      const last = samples.at(-1);
      return first && last && last.start > first.start ? Math.round((samples.length / ((last.start - first.start) / 1000)) * 10) / 10 : 0;
    },
    stop: async () => {
      running = false;
      if (child && child.exitCode === null) {
        const exited = new Promise((resolve) => child.once('exit', resolve));
        child.kill();
        await exited;
      }
    },
  };
}

/** The processes of a tree, largest first: what each one is and how much resident memory it holds. */
function processesOf(rows, rootPid, what) {
  const children = new Map();
  for (const row of rows) {
    const list = children.get(row.ppid) ?? [];
    list.push(row);
    children.set(row.ppid, list);
  }
  const out = [];
  const visit = (row) => {
    const { name, command } = what(row);
    // Chromium names the role of a process on its command line; the process without a role is the browser itself.
    const type = /--type=([\w-]+)/.exec(command)?.[1] ?? 'main';
    const subType = /--utility-sub-type=([\w.]+)/.exec(command)?.[1];
    out.push({ name, type: subType ? `${type}/${subType}` : type, rss: roundMb(row.rss) });
    for (const childOf of children.get(row.pid) ?? []) visit(childOf);
  };
  const root = rows.find((row) => row.pid === rootPid);
  if (root) visit(root);
  return out.sort((a, b) => b.rss - a.rss);
}

/** What a Windows process is: its image name and its command line, as the query returned them. */
const windowsWhat = (row, table) => {
  const entry = table.get(row.pid);
  return { name: String(entry?.Name ?? ''), command: String(entry?.CommandLine ?? '') };
};

const linuxRead = (pid, file) => {
  try {
    return readFileSync(`/proc/${pid}/${file}`, 'utf8');
  } catch {
    // The process ended between the snapshot and this read.
    return '';
  }
};
/** What a Linux process is: its name and its command line, from /proc. */
const linuxWhat = (row) => ({ name: linuxRead(row.pid, 'comm').trim(), command: linuxRead(row.pid, 'cmdline') });

/** Memory the container's control group is charged right now, bytes; 0 outside one that reports it. */
const cgroupUsage = () => {
  for (const file of ['/sys/fs/cgroup/memory.current', '/sys/fs/cgroup/memory/memory.usage_in_bytes']) {
    try {
      const value = Number(readFileSync(file, 'utf8').trim());
      if (Number.isFinite(value)) return value;
    } catch {
      // Not in a control group of that version.
    }
  }
  return 0;
};

// ---- figures ------------------------------------------------------------------------------------

const median = (values) => {
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[mid] : Math.round((sorted[mid - 1] + sorted[mid]) / 2);
};
/** Smallest, middle and largest of a list of durations, in whole milliseconds. */
const spread = (values) => {
  const rounded = values.map((value) => Math.round(value));
  return { min: Math.min(...rounded), median: median(rounded), max: Math.max(...rounded) };
};
const roundMb = (bytes) => Math.round(bytes / MB);

/**
 * The sample with the largest sum of resident sets that overlaps any of the
 * given runs, or null when none does. It carries the most the whole container
 * was charged in that time, which is what a memory limit of the container acts
 * on: the sum of working sets counts the browser program once per process.
 */
const peakOf = (samples, runs) => {
  let best = null;
  let container = 0;
  for (const sample of samples) {
    if (!runs.some((run) => sample.start <= run.ended && sample.end >= run.started)) continue;
    container = Math.max(container, sample.container);
    if (!best || sample.rss > best.rss) best = sample;
  }
  return best ? { ...best, container } : null;
};
/** The last sample taken inside a time window; null when there is none. */
const lastOf = (samples, from, to) => {
  let found = null;
  for (const sample of samples) if (sample.start >= from && sample.start <= to) found = sample;
  return found;
};
/** A memory sample in MB: what the tree holds, and the service's own share of it, the rest being the browser it launched. */
const memoryFigure = (sample) =>
  sample
    ? {
        resident_sum: roundMb(sample.rss),
        // Only inside a container that reports its control group.
        ...(sample.container ? { container: roundMb(sample.container) } : {}),
        service_rss: roundMb(sample.service_rss),
        browser_rss: roundMb(sample.rss - sample.service_rss),
        private: roundMb(sample.private),
        processes: sample.processes,
      }
    : null;

/** Timing figures of renders of the same input. The phases are those of the run in the middle. */
const runsOf = (runs) => {
  const middle = [...runs].sort((a, b) => a.manifest.timings_ms.total - b.manifest.timings_ms.total)[Math.floor(runs.length / 2)];
  // Everything but remarks, as `page/code`: a render that is not clean says why.
  const findings = [...new Set(runs.flatMap((run) => run.manifest.health.issues.filter((issue) => issue.severity !== 'info').map((issue) => `${issue.page}/${issue.code}`)))];
  return {
    runs: runs.length,
    wall_ms: spread(runs.map((run) => run.ms)),
    service_ms: spread(runs.map((run) => run.manifest.timings_ms.total)),
    phases_ms: middle.manifest.timings_ms,
    zip_bytes: middle.zipBytes,
    pages: middle.manifest.pages.length,
    page_chars: middle.manifest.pages.map((page) => page.chars),
    health_ok: findings.length === 0,
    findings,
  };
};

// ---- main ---------------------------------------------------------------------------------------

async function main() {
  const scratch = mkdtempSync(join(tmpdir(), 'docsvc-bench-'));
  const token = randomBytes(24).toString('hex');
  const service = launchService(SERVICE_ENV(), token, scratch);
  let sampler = null;
  let browserPid = null;
  try {
    const listening = await service.listening;
    const port = listening.port;

    const post = async (path, body) => {
      const startedAt = performance.now();
      const response = await fetch(`http://127.0.0.1:${port}${path}`, {
        method: 'POST',
        headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json' },
        body: JSON.stringify(body),
      });
      const bytes = Buffer.from(await response.arrayBuffer());
      const ended = performance.now();
      if (!response.ok) throw new Error(`${path} answered ${response.status}: ${bytes.toString('utf8').slice(0, 400)}`);
      return { started: startedAt, ended, ms: ended - startedAt, bytes };
    };
    const getJson = async (path) => {
      const response = await fetch(`http://127.0.0.1:${port}${path}`, { headers: { authorization: `Bearer ${token}` } });
      if (!response.ok) throw new Error(`${path} answered ${response.status}`);
      return response.json();
    };
    const compose = async (content, kind) => {
      const { ms, bytes } = await post('/v1/compose', { content, kind });
      const result = JSON.parse(bytes.toString('utf8'));
      return { ms, html: result.html, pages: result.pages.length, warnings: result.warnings };
    };
    const render = async (html, formats, screenshot) => {
      const reply = await post('/v1/render', { html, formats, screenshot });
      const manifest = JSON.parse(strFromU8(unzipSync(new Uint8Array(reply.bytes))['manifest.json']));
      return { ...reply, zipBytes: reply.bytes.length, manifest };
    };
    const renderMany = async (html, spec, count) => {
      const runs = [];
      for (let i = 0; i < count; i++) runs.push(await render(html, spec.formats, spec.screenshot));
      return runs;
    };

    sampler = startSampler(service.child.pid, SHOW_PROCESSES ? (WINDOWS ? windowsWhat : linuxWhat) : null);
    for (let i = 0; i < 400 && !sampler.samples.length; i++) await sleep(50);
    if (!sampler.samples.length) throw new Error('no memory sample arrived: the process table cannot be read on this machine');

    const FULL = {
      slides: { formats: ['pptx', 'pptx-images', 'docx', 'pdf'], screenshot: true },
      document: { formats: ['docx', 'pdf'], screenshot: true },
    };
    const LEAN = { formats: ['pdf'], screenshot: false };
    const cases = {};
    const fits = [];

    if (ONLY !== 'document') {
      const deck = slideDeck(PAGES);
      const composed = [];
      for (let i = 0; i < 3; i++) composed.push(await compose(deck, 'slides'));
      const html = composed[0].html;
      // The very first job after the service started: it pays for starting the browser.
      const cold = await render(html, FULL.slides.formats, FULL.slides.screenshot);
      browserPid = getBrowserPid(service.events);
      const warm = await renderMany(html, FULL.slides, RUNS);
      const lean = await renderMany(html, LEAN, RUNS);
      await sleep(1300);
      cases.slides = {
        html,
        full: FULL.slides,
        composed_pages: composed[0].pages,
        compose_ms: spread(composed.map((run) => run.ms)),
        warnings: composed[0].warnings,
        cold,
        warm,
        lean,
        idle_window: [lean.at(-1).ended + 600, performance.now()],
      };
    }

    if (ONLY !== 'slides') {
      // The service paginates a document, so its page count is known only after a render: the length is adjusted until it is the one asked for.
      let paragraphs = 16;
      let content = documentContent(paragraphs);
      for (let attempt = 1; attempt <= 6; attempt++) {
        const html = (await compose(content, 'document')).html;
        const run = await render(html, FULL.document.formats, FULL.document.screenshot);
        fits.push({ attempt, paragraphs, pages: run.manifest.pages.length });
        if (run.manifest.pages.length === PAGES) break;
        const missing = PAGES - run.manifest.pages.length;
        const step = Math.round((paragraphs * missing) / Math.max(1, run.manifest.pages.length - 2));
        paragraphs = Math.max(4, paragraphs + (step === 0 ? Math.sign(missing) : step));
        content = documentContent(paragraphs);
      }
      const composed = [];
      for (let i = 0; i < 3; i++) composed.push(await compose(content, 'document'));
      const html = composed[0].html;
      const warm = await renderMany(html, FULL.document, RUNS);
      const lean = await renderMany(html, LEAN, RUNS);
      await sleep(1300);
      cases.document = {
        html,
        full: FULL.document,
        composed_pages: composed[0].pages,
        compose_ms: spread(composed.map((run) => run.ms)),
        warnings: composed[0].warnings,
        fits,
        warm,
        lean,
        idle_window: [lean.at(-1).ended + 600, performance.now()],
      };
      browserPid = getBrowserPid(service.events) ?? browserPid;
    }

    // Jobs sent at the same time: what the service makes of its concurrency.
    const batches = [];
    if (PARALLEL > 1) {
      const item = cases.slides ?? cases.document;
      for (let i = 0; i < RUNS; i++) {
        const started = performance.now();
        const runs = await Promise.all(Array.from({ length: PARALLEL }, () => render(item.html, item.full.formats, item.full.screenshot)));
        batches.push({ started, ended: performance.now(), runs });
      }
    }

    // The first job after the browser was dropped for being idle.
    await sleep(IDLE_STOP_SECONDS * 1000);
    const stopped = await (async () => {
      const deadline = Date.now() + 20_000;
      for (;;) {
        const stats = await getJson('/stats');
        if (!stats.browser.up) return stats;
        if (Date.now() > deadline) throw new Error('the browser was not stopped after the idle period');
        await sleep(500);
      }
    })();
    // The browser's processes leave a moment after it reports itself down: read the service alone from a sample taken after that.
    await sleep(1500);
    const settledAt = performance.now();
    for (let i = 0; i < 200 && !sampler.samples.some((sample) => sample.start >= settledAt); i++) await sleep(50);
    const serviceAloneAfter = memoryFigure(lastOf(sampler.samples, settledAt, Infinity));
    const again = cases.slides ?? cases.document;
    const restart = await render(again.html, again.full.formats, again.full.screenshot);

    const samples = sampler.samples;
    /** The same object without the entries that have no value. */
    const defined = (object) => Object.fromEntries(Object.entries(object).filter(([, value]) => value !== undefined));
    const peaks = defined({
      peak_slides_full: cases.slides && peakOf(samples, [cases.slides.cold, ...cases.slides.warm]),
      peak_slides_pdf_only: cases.slides && peakOf(samples, cases.slides.lean),
      peak_document_full: cases.document && peakOf(samples, cases.document.warm),
      peak_document_pdf_only: cases.document && peakOf(samples, cases.document.lean),
      peak_first_job_after_idle: peakOf(samples, [restart]),
      peak_at_once: batches.length ? peakOf(samples, batches) : undefined,
    });
    const report = {
      platform: `${process.platform} ${release()} ${process.arch}`,
      node: process.version,
      cpus: cpus().length,
      pages: PAGES,
      runs: RUNS,
      browser: { path: listening.browser, version: service.events.filter((event) => event.event === 'browser_started').at(-1)?.version ?? null },
      limits: {
        max_concurrency: listening.max_concurrency,
        light_concurrency: listening.light_concurrency,
        max_queue: listening.max_queue,
        job_timeout_ms: listening.job_timeout_ms,
        idle_stop_seconds: listening.idle_stop_seconds,
      },
      sampling_per_second: sampler.rate(),
      cases: Object.fromEntries(
        Object.entries(cases).map(([kind, item]) => [
          kind,
          {
            composed_pages: item.composed_pages,
            compose_ms: item.compose_ms,
            warnings: item.warnings,
            ...(item.cold ? { cold: runsOf([item.cold]) } : {}),
            full: runsOf(item.warm),
            pdf_only: runsOf(item.lean),
            ...(item.fits ? { fits: item.fits } : {}),
          },
        ]),
      ),
      restart: { ...runsOf([restart]), note: `first job after the browser was dropped for ${IDLE_STOP_SECONDS} s of idleness` },
      ...(batches.length
        ? {
            at_once: {
              jobs: PARALLEL,
              batches: batches.length,
              batch_ms: spread(batches.map((batch) => batch.ended - batch.started)),
              job_ms: spread(batches.flatMap((batch) => batch.runs.map((run) => run.ms))),
              note: `${PARALLEL} full renders sent at the same time, ${batches.length} times`,
            },
          }
        : {}),
      memory_mb: defined({
        service_alone_before_any_job: memoryFigure(samples[0]),
        browser_up_between_jobs_slides: memoryFigure(lastOf(samples, ...cases.slides?.idle_window ?? [])),
        browser_up_between_jobs_document: memoryFigure(lastOf(samples, ...cases.document?.idle_window ?? [])),
        ...Object.fromEntries(Object.entries(peaks).map(([name, sample]) => [name, memoryFigure(sample)])),
        service_alone_after_browser_stopped: serviceAloneAfter,
        reported_by_stats_after_stop: { node_rss: roundMb(stopped.memory.node_rss_bytes), browser_rss: stopped.memory.browser_rss_bytes },
      }),
      ...(SHOW_PROCESSES ? { processes_at_peak_mb: Object.fromEntries(Object.entries(peaks).map(([name, sample]) => [name, sample.detail])) } : {}),
    };

    if (JSON_OUT) {
      process.stdout.write(`${JSON.stringify(report, null, 2)}\n`);
      return 0;
    }

    const out = (line = '') => process.stdout.write(`${line}\n`);
    const ms = (figure) => `${figure.min} / ${figure.median} / ${figure.max}`;
    const show = (label, item) => {
      out(`  ${label.padEnd(24)}${item.runs} run(s): wall ${ms(item.wall_ms)} ms; inside the service ${ms(item.service_ms)} ms; zip ${(item.zip_bytes / MB).toFixed(2)} MB; health ${item.health_ok ? 'clean' : `NOT clean: ${item.findings.join(', ')}`}`);
      out(`  ${''.padEnd(24)}phases of the middle run (ms): ${Object.entries(item.phases_ms).map(([name, value]) => `${name} ${value}`).join(' | ')}`);
      if (!item.health_ok) out(`  ${''.padEnd(24)}visible characters per page of the middle run: ${item.page_chars.join(', ')}`);
    };
    const memoryLine = (name, figure) => {
      if (figure && typeof figure === 'object' && 'resident_sum' in figure) {
        out(
          `  ${name.padEnd(36)}${figure.resident_sum} MB working sets = service ${figure.service_rss} + browser ${figure.browser_rss}` +
            `${figure.container ? `; whole container ${figure.container} MB` : ''}; private ${figure.private} MB; ${figure.processes} processes`,
        );
      } else out(`  ${name.padEnd(36)}${JSON.stringify(figure)}`);
    };

    out('document-service bench');
    out(`  platform   ${report.platform}, node ${report.node}, ${report.cpus} cpus`);
    out(`  browser    ${report.browser.path ?? 'not reported'} (${report.browser.version ?? 'version not reported'})`);
    out(`  limits     max_concurrency=${report.limits.max_concurrency} light_concurrency=${report.limits.light_concurrency} max_queue=${report.limits.max_queue} job_timeout_ms=${report.limits.job_timeout_ms} idle_stop_seconds=${report.limits.idle_stop_seconds}`);
    out(`  timing     wall = as the caller sees it; min / median / max in ms`);
    out(`  memory     in MB, sampled ${report.sampling_per_second} times a second while the jobs ran: the service process and the browser it launched`);
    for (const [kind, item] of Object.entries(report.cases)) {
      out();
      out(`${kind}: ${PAGES} pages (${item.composed_pages} after compose${item.warnings.length ? `, warnings: ${item.warnings.join('；')}` : ', no warnings'})`);
      out(`  ${'compose'.padEnd(24)}${ms(item.compose_ms)} ms over 3 runs`);
      if (item.cold) show('first job, cold browser', item.cold);
      show('all formats + screenshots', item.full);
      show('pdf only, no screenshots', item.pdf_only);
      if (item.fits) out(`  ${'length'.padEnd(24)}${item.fits.map((fit) => `${fit.paragraphs} paragraphs made ${fit.pages} pages`).join(', ')}`);
    }
    out();
    show('first job after idle', report.restart);
    if (report.at_once) out(`  ${'jobs sent at once'.padEnd(24)}${report.at_once.jobs} at a time, ${report.at_once.batches} times: a batch of them ${ms(report.at_once.batch_ms)} ms; one job in a batch ${ms(report.at_once.job_ms)} ms`);
    out();
    out('memory');
    for (const [name, figure] of Object.entries(report.memory_mb)) memoryLine(name, figure);
    for (const [name, processes] of Object.entries(report.processes_at_peak_mb ?? {})) {
      out();
      out(`  processes at ${name}, largest first`);
      for (const item of processes) out(`    ${String(item.rss).padStart(5)} MB  ${item.name}  ${item.type}`);
    }
    return 0;
  } finally {
    await sampler?.stop();
    await stopService(service, browserPid);
    for (let attempt = 0; attempt < 10; attempt++) {
      const gone = (() => {
        try {
          rmSync(scratch, { recursive: true, force: true });
          return true;
        } catch {
          return false;
        }
      })();
      if (gone) break;
      await sleep(300);
    }
  }
}

/** Id of the browser process as the service reported it. */
const getBrowserPid = (events) => events.filter((event) => event.event === 'browser_started').at(-1)?.pid ?? null;

main().then(
  (code) => process.exit(code),
  (err) => {
    process.stderr.write(`bench failed: ${err instanceof Error ? err.message : String(err)}\n`);
    process.exit(1);
  },
);
