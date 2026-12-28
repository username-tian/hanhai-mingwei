/**
 * The icon set of the design system: a few dozen line drawings the service
 * carries itself. A page names one by a class, `<span class="ico ico-search">`,
 * and the stylesheet draws it as a mask, so nothing is fetched, no model-written
 * markup reaches the page, and the editable PowerPoint gets each one as a
 * picture rasterised from the very same drawing.
 *
 * Which icon suits a card is read off its words where the model named none.
 */

/** Every icon, as the inside of a 24×24 SVG drawn with a 2px round stroke. */
const DRAWINGS = {
  search: '<circle cx="11" cy="11" r="6"/><path d="M15.5 15.5 20 20"/>',
  file: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/><path d="M9 12h6M9 16h6"/>',
  database: '<ellipse cx="12" cy="6" rx="7" ry="3"/><path d="M5 6v12c0 1.7 3.1 3 7 3s7-1.3 7-3V6"/><path d="M5 12c0 1.7 3.1 3 7 3s7-1.3 7-3"/>',
  shield: '<path d="M12 3l8 3v6c0 4.5-3.4 7.8-8 9-4.6-1.2-8-4.5-8-9V6z"/><path d="M9 12l2 2 4-4"/>',
  lock: '<rect x="5" y="11" width="14" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>',
  users: '<circle cx="9" cy="8" r="3.5"/><path d="M3 20c0-3.3 2.7-6 6-6s6 2.7 6 6"/><circle cx="17" cy="9" r="2.5"/><path d="M17 14c2.5 0 4.5 2 4.5 4.5"/>',
  layers: '<path d="M12 3l9 5-9 5-9-5z"/><path d="M3 13l9 5 9-5"/><path d="M3 17.5l9 5 9-5"/>',
  flow: '<rect x="3" y="4" width="6" height="5" rx="1"/><rect x="15" y="10" width="6" height="5" rx="1"/><rect x="3" y="16" width="6" height="5" rx="1"/><path d="M9 6.5h3.5v6H15"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3.5 2"/>',
  chart: '<path d="M4 20V4"/><path d="M4 20h16"/><path d="M8 16v-5M13 16V8M18 16v-3"/>',
  spark: '<path d="M12 3l2.2 6.8L21 12l-6.8 2.2L12 21l-2.2-6.8L3 12l6.8-2.2z"/>',
  target: '<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="5"/><circle cx="12" cy="12" r="1"/>',
  check: '<circle cx="12" cy="12" r="9"/><path d="M8 12.5l2.8 2.8L16.5 9"/>',
  network: '<circle cx="12" cy="5" r="2.5"/><circle cx="5" cy="18" r="2.5"/><circle cx="19" cy="18" r="2.5"/><path d="M10.8 7.2 6.2 15.8M13.2 7.2l4.6 8.6M7.5 18h9"/>',
  cloud: '<path d="M7 18a4 4 0 0 1-.6-8A6 6 0 0 1 18 9.5 4.3 4.3 0 0 1 17.5 18z"/>',
  building: '<rect x="5" y="3" width="14" height="18"/><path d="M9 7h2M13 7h2M9 11h2M13 11h2M9 15h2M13 15h2M10 21v-3h4v3"/>',
  message: '<path d="M4 5h16v11H9l-5 4z"/>',
  briefcase: '<rect x="3" y="7" width="18" height="13" rx="2"/><path d="M9 7V5a2 2 0 0 1 2-2h2a2 2 0 0 1 2 2v2"/><path d="M3 12h18"/>',
  book: '<path d="M4 5a2 2 0 0 1 2-2h14v16H6a2 2 0 0 0-2 2z"/><path d="M4 19a2 2 0 0 0 2 2h14"/>',
  link: '<path d="M10 14l4-4"/><path d="M8 16l-1.5 1.5a3.5 3.5 0 0 1-5-5L4 10a3.5 3.5 0 0 1 5 0"/><path d="M16 8l1.5-1.5a3.5 3.5 0 0 1 5 5L20 14a3.5 3.5 0 0 1-5 0"/>',
} as const;

export type IconName = keyof typeof DRAWINGS;

export const ICON_NAMES: readonly IconName[] = Object.keys(DRAWINGS) as IconName[];

const isIconName = (value: unknown): value is IconName => typeof value === 'string' && Object.hasOwn(DRAWINGS, value.trim().toLowerCase());

/** The icon something was named after, in the form its class is written in; null for any other value. */
export const iconOf = (value: unknown): IconName | null => (isIconName(value) ? (value.trim().toLowerCase() as IconName) : null);

const svgDataUrl = (name: IconName): string => {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${DRAWINGS[name]}</svg>`;
  // Everything that could end the quoted url() early is per cent encoded; the data URL then holds no quote at all.
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
};

const ICON_URLS: Record<IconName, string> = Object.fromEntries(ICON_NAMES.map((name) => [name, svgDataUrl(name)])) as Record<IconName, string>;

/** The icon class names, for a stylesheet that only tells a model what it may write. */
export const iconNamesCss = (): string => `/* 图标：写 <span class="ico ico-名称"></span>，可用的有 ${ICON_NAMES.map((name) => `.${`ico-${name}`}`).join(' ')} */`;

/** The icon rules of the stylesheet a page is drawn with: one mask per icon, in the colour of the text around it. */
export const iconCss = (): string => [
  '.ico{display:inline-block;flex:none;width:1em;height:1em;background-color:currentColor;vertical-align:-.125em;-webkit-mask-repeat:no-repeat;mask-repeat:no-repeat;-webkit-mask-position:center;mask-position:center;-webkit-mask-size:contain;mask-size:contain}',
  ...ICON_NAMES.map((name) => `.ico-${name}{-webkit-mask-image:url("${ICON_URLS[name]}");mask-image:url("${ICON_URLS[name]}")}`),
].join('\n');

/** Which icon suits a card, column, step or layer, read off its words. The first match wins. */
const SUGGESTIONS: ReadonlyArray<readonly [IconName, RegExp]> = [
  ['shield', /安全|权限|合规|审计|加密|隐私|防护|风控|脱敏/],
  ['lock', /密码|登录|认证|账号/],
  ['search', /检索|搜索|查询|查找|问答|召回|搜索/],
  ['users', /团队|人员|员工|协同|协作|沟通|组织|成员|培训|人力/],
  ['flow', /流程|实施|步骤|部署|上线|落地|集成|对接|迁移/],
  ['layers', /架构|体系|平台|技术栈|中台|底座|方案/],
  ['database', /数据|存储|资产|语料|库/],
  ['file', /文档|知识|资料|内容|文件|归档|撰写|写作|纪要|报告/],
  ['clock', /周期|耗时|时间|时效|效率|进度|时长/],
  ['chart', /分析|统计|报表|指标|监控|洞察|趋势|评估/],
  ['spark', /智能|大模型|\bAI\b|模型|生成|助手|\bAgent\b/i],
  ['target', /目标|成效|价值|成果|收益|痛点|背景/],
  ['network', /网络|接入|连接|节点/],
  ['cloud', /云|SaaS|部署/i],
  ['building', /企业|公司|部门|集团/],
  ['message', /消息|通知|客服|对话|反馈/],
  ['briefcase', /办公|业务|会议|日程|审批|管理/],
  ['book', /制度|规范|手册|指南|标准|教程/],
  ['check', /完成|保障|支持/],
  ['link', /关联|引用|链接/],
];

/** The icon that suits a text, or null when none of them clearly does. */
export function suggestIcon(text: string): IconName | null {
  const said = text.trim();
  if (!said) return null;
  for (const [name, cue] of SUGGESTIONS) if (cue.test(said)) return name;
  return null;
}
