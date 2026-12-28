// Checks a running service from inside its container: health, authentication, compose,
// render in every format, and the figures /stats reports. Reads the token from the
// container's environment and never prints it.
//
//   IMAGE=document-service:0.1.0 sh scripts/check-image.sh      (runs this in the container)
import { createRequire } from 'node:module';

const require = createRequire('/app/package.json');
const { strFromU8, unzipSync } = require('fflate');
const base = process.env.SMOKE_URL ?? 'http://127.0.0.1:8790';
const token = process.env.DOCUMENT_SERVICE_TOKEN ?? '';
if (!token) throw new Error('DOCUMENT_SERVICE_TOKEN is not set');

const call = async (path, body) => {
  const response = await fetch(base + path, body === undefined
    ? { headers: { authorization: `Bearer ${token}` } }
    : { method: 'POST', headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json' }, body: JSON.stringify(body) });
  const bytes = Buffer.from(await response.arrayBuffer());
  if (!response.ok) throw new Error(`${path} answered ${response.status}: ${bytes.toString('utf8').slice(0, 300)}`);
  return bytes;
};

const health = await (await fetch(`${base}/healthz`)).json();
console.log(`healthz, no token: ${JSON.stringify(health)}`);
const refused = await fetch(`${base}/v1/compose`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}' });
if (refused.status !== 401) throw new Error(`POST /v1/compose without a token answered ${refused.status}, not 401`);
console.log(`POST /v1/compose without a token answers 401`);

const PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const deck = {
  theme: 'navy',
  slides: [
    { layout: 'cover', kicker: '试点汇报', title: '企业知识库平台三个月试点总结', lead: '阶段性成果与下一步计划', meta: '信息中心 · 2026 年 12 月' },
    { title: '为什么要建企业知识库', bullets: ['文档散落在各业务系统，查找平均要十余分钟', '新员工上手慢，经验依赖老员工口口相传', '制度更新后旧版本仍在流转，版本难统一', '重复问答多，业务骨干疲于应对'], callout: '知识找不到、用不上，是试点要解决的核心问题' },
    { title: '试点前后的变化', columns: [{ heading: '试点前', points: ['查找靠问人和翻目录', '制度版本新旧混杂'] }, { heading: '试点后', points: ['一个入口全文检索', '发布即生效，旧版自动归档'] }] },
    { title: '各部门接入情况', table: { header: ['部门', '接入文档', '活跃用户', '问答次数'], rows: [['办公室', '1,240', '86', '3,420'], ['财务部', '860', '54', '1,980'], ['生产管理部', '2,310', '142', '5,860']] } },
    { title: '月度问答次数', chart: { items: [{ label: '9月', value: 2380 }, { label: '10月', value: 4160 }, { label: '11月', value: 5870 }, { label: '12月', value: 7620 }] }, callout: '四个月增长五倍' },
    { title: '关键指标', stats: [{ value: '97.2%', label: '回答带出处', note: '提高 21 个百分点' }, { value: '1286人', label: '月活跃用户', note: '增长 5 倍' }] },
    { title: '平台架构', image: PNG, bullets: ['左侧为知识接入层，右侧为应用层', '检索服务与问答服务可以独立扩容'] },
  ],
};
const render = async (html, formats, screenshot) => {
  const zip = unzipSync(new Uint8Array(await call('/v1/render', { html, formats, screenshot })));
  return { manifest: JSON.parse(strFromU8(zip['manifest.json'])), names: Object.keys(zip) };
};
const failures = (manifest) => manifest.health.issues.filter((issue) => issue.severity === 'error').map((issue) => `${issue.page}/${issue.code}`);
const show = (manifest) => `health ok=${manifest.health.ok}; issues=${manifest.health.issues.map((issue) => `${issue.severity}:${issue.page}/${issue.code}`).join(',') || 'none'}; files=${manifest.files.map((file) => `${file.format}:${file.bytes}`).join(',')}`;

const composed = JSON.parse((await call('/v1/compose', { content: deck, kind: 'slides' })).toString('utf8'));
const slides = await render(composed.html, ['pptx', 'pptx-images', 'docx', 'pdf'], true);
if (slides.manifest.pages.length !== composed.pages.length || failures(slides.manifest).length) throw new Error(`slides: ${slides.manifest.pages.length} of ${composed.pages.length} pages, errors ${failures(slides.manifest).join(',')}`);
console.log(`slides: composed ${composed.pages.length} pages, rendered ${slides.manifest.pages.length}, ${slides.names.length} entries in the zip; ${show(slides.manifest)}`);

const document = { title: '企业知识库平台三个月试点总结报告', subtitle: '内部资料', meta: '信息中心', blocks: [
  { type: 'h2', text: '一、试点背景与目标' },
  ...Array.from({ length: 14 }, (_, i) => ({ type: 'p', text: `第${i + 1}节：试点期间，信息中心牵头完成了知识库平台的部署，并先后对接了办公自动化、制度管理和项目档案三个业务系统，一线人员普遍反映查找制度细节比过去方便很多。` })),
  { type: 'h2', text: '二、下一步计划' },
  { type: 'table', caption: '表 1  推广阶段安排', header: ['阶段', '时间', '范围', '重点'], rows: [['第一阶段', '一月', '三个部门', '复杂表格识别'], ['第二阶段', '二月', '全单位', '移动端检索']] },
  { type: 'p', text: '以上安排按季度滚动复核。' },
] };
const doc = JSON.parse((await call('/v1/compose', { content: document, kind: 'document' })).toString('utf8'));
const pages = await render(doc.html, ['docx', 'pdf'], true);
if (failures(pages.manifest).length) throw new Error(`document: errors ${failures(pages.manifest).join(',')}`);
console.log(`document: rendered ${pages.manifest.pages.length} pages; ${show(pages.manifest)}`);

const stats = JSON.parse((await call('/stats')).toString('utf8'));
if (!stats.browser.up || stats.queue.jobs.failed) throw new Error(`stats: browser ${JSON.stringify(stats.browser)}, jobs ${JSON.stringify(stats.queue.jobs)}`);
// With the browser up, /stats reports both of its memory figures; the private one is never above the sum of working sets.
const { browser_rss_bytes: rss, browser_private_bytes: privateBytes } = stats.memory;
if (!(rss > 0) || !(privateBytes > 0) || privateBytes > rss) throw new Error(`stats.memory: ${JSON.stringify(stats.memory)}`);
console.log(`stats: browser up, version ${stats.browser.version}; jobs ${JSON.stringify(stats.queue.jobs)}; browser memory ${Math.round(privateBytes / 1048576)} MB private of ${Math.round(rss / 1048576)} MB working sets`);
