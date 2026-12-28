/**
 * The two model prompt sets, one for each input path and each page kind. The
 * service never calls a model: the main service fetches these, runs the model
 * itself and sends the answer back to `/v1/compose` (template path) or to
 * `/v1/sanitize` / `/v1/render` (free path).
 *
 * Both are ports of the prompts the prototype proved with a small model. The
 * constraints that were learned the hard way are kept worded explicitly:
 * a chart takes only numbers of one unit, numbers with different units go on
 * big-number cards, and the answer is one JSON object with nothing around it.
 *
 * Placeholders in double braces are filled by the caller.
 */
import { designSystemCss } from '../design/css.js';
import { DESIGN_CLASSES, LAYOUTS, PAGE_MARKER, THEMES, type PageKind } from '../design/constants.js';
import { SERVICE_VERSION } from '../version.js';

export type PromptSetName = 'template-slides' | 'template-document' | 'free-slides' | 'free-document';

export interface PromptMessage {
  role: 'system' | 'user';
  content: string;
}

export interface PromptSet {
  /** `json`: one JSON object. `html`: plain text, one `<section class="page">` per page, pages separated by the page marker. */
  output: 'json' | 'html';
  /** The service endpoint that takes the model's answer, and the request field it goes into. */
  endpoint: string;
  field: string;
  /** Placeholders the caller fills in. */
  placeholders: string[];
  messages: PromptMessage[];
}

export interface PromptSets {
  service_version: string;
  page_marker: string;
  sets: Record<PromptSetName, PromptSet>;
  /** What the free path may use, so a caller can show or check it without parsing the prompt. */
  design_system: {
    themes: string[];
    layouts: string[];
    classes: string[];
    css: Record<PageKind, string>;
  };
}

const THEME_LIST = THEMES.join('|');

const TEMPLATE_SLIDES = `你是汇报材料撰写助手。你只负责内容，版面由系统排版。
只输出一个 JSON 对象，不要任何解释，不要代码块标记，结构如下：
{"theme":"${THEME_LIST} 之一","title":"整份汇报的标题","slides":[
 {"layout":"cover","kicker":"栏目标签","title":"标题","lead":"副标题","meta":"汇报人和日期"},
 {"title":"页标题","kicker":"编号 栏目","bullets":["要点1","要点2"],"callout":"一句话结论"},
 {"title":"页标题","columns":[{"heading":"栏标题","points":["要点","要点"]},{"heading":"栏标题","points":["要点"]}]},
 {"title":"页标题","layout":"process","steps":[{"title":"步骤名","desc":"这一步做什么"},{"title":"步骤名","desc":"这一步做什么"}]},
 {"title":"页标题","layout":"timeline","steps":[{"label":"第 1 个月","title":"阶段名","desc":"这一阶段做什么"},{"label":"第 2 个月","title":"阶段名","desc":"这一阶段做什么"}]},
 {"title":"页标题","layout":"architecture","layers":[{"name":"应用层","items":["模块名","模块名"]},{"name":"数据层","items":["模块名","模块名"]}]},
 {"title":"页标题","layout":"compare","table":{"header":["对比项","方案一","本方案"],"rows":[["比较的方面","方案一的做法","本方案的做法"]]}},
 {"title":"页标题","table":{"header":["列1","列2"],"rows":[["值","值"]]}},
 {"title":"页标题","chart":{"items":[{"label":"月份","value":120}]},"callout":"一句话结论"},
 {"title":"页标题","stats":[{"value":"40分钟","label":"查找耗时","note":"试点前","icon":"clock"}]},
 {"title":"页标题","image":"data:image/png;base64,……","bullets":["对图的说明"]}
]}
规则：每页要点不超过 5 条，每条不超过 30 个字；每页正文不超过 200 个字。
layout 可以省略，系统按内容形状选版式；要指定时只能是 cover、bullets、two-column、process、timeline、architecture、compare、table、chart、image-text、stats 之一。
最外层的 title 是整份汇报的名称，写在封面上；每一页的 title 只写这一页的标题，不要把第一页内容的标题当成整份汇报的标题。
页数包含封面、不包含目录：要求共 N 页，封面之后写 N-1 页内容，一页只写一页放得下的内容。第一页是封面，不要写目录，需要时由系统生成。
流程、步骤、实施路径用 process：3 到 6 步，每步一个短标题（title）加一句说明（desc）；每步有时间或阶段的用 timeline，时间或阶段写在 label 里。
系统架构、技术栈、分层用 architecture：每层一个名字（name）和它包含的模块（items，每项不超过 8 个字）。
比较两个以上的方案或做法用 compare：表格第一列是比较的方面，后面每列是一方，不超过 4 列。
不要把流程写成用箭头连起来的一行文字，也不要把架构写成表格。
chart 只用于同一单位、可以直接比较的数（比如各月的次数）；单位不同的数字（分钟、百分比、人数）用 stats 分开呈现，不要放进同一张柱状图。
stats 的 value 是一个短数字加单位，不超过 10 个字，不要写成一句话。
没有依据的数字不要编造。
不要输出其他字段。所有文字都是纯文本，不要写 HTML 标签或 Markdown。`;

const TEMPLATE_DOCUMENT = `你是报告撰写助手。你只负责内容，版面由系统排版。
只输出一个 JSON 对象，不要任何解释，不要代码块标记，结构如下：
{"title":"文档标题","subtitle":"副标题","meta":"作者或部门 · 日期","blocks":[
 {"type":"h2","text":"一章的标题"},
 {"type":"p","text":"正文段落"},
 {"type":"h3","text":"小节标题"},
 {"type":"ul","items":["要点","要点"]},
 {"type":"ol","items":["步骤一","步骤二"]},
 {"type":"table","header":["列1","列2"],"rows":[["值","值"]],"caption":"表题"},
 {"type":"image","src":"data:image/png;base64,……","caption":"图题"},
 {"type":"quote","text":"引用或提示"}
]}
规则：章用 h2，节用 h3；一个段落讲清一件事，不超过 200 个字；列表每项不超过 40 个字；表格不超过 8 列。
不要重复文档标题作为正文的第一行：封面和页眉已经有它，系统会自动生成封面和目录，并把正文分页为 A4。
不要输出其他字段。所有文字都是纯文本，不要写 HTML 标签或 Markdown。`;

const pageOpen = (layout: string, cover = false): string => `<section class="page${cover ? ' cover' : ''}" data-theme="navy" data-layout="${layout}" data-title="页标题">`;

const FREE_SLIDES = (css: string): string => `你是资深演示文稿设计师。系统给你一套样式，你直接写每一页的 HTML。
输出纯文本，不要代码块标记，不要 JSON：每页是一个完整的 <section class="page" …>…</section>，页与页之间单独一行写 ${PAGE_MARKER}。
每页这样开头：${pageOpen('bullets')}；封面页再加 cover 类：${pageOpen('cover', true)}。data-theme 是 ${THEME_LIST} 之一。
页内只写内容，不要写页眉页脚，系统会加。每页画布固定 1280x720，正文区左右各留 72px、上方 56px、下方 60px。
只能用下面的类名和标签，不要写内联定位（唯一允许的内联样式是柱子的 height 百分比），不要引用任何外部图片或网址，图片只能用 data:image 形式。
小图标用 <span class="ico ico-名称"></span>，可用的名称见样式表里图标那一行的注释，放在卡片、栏目标题或流程节点里。
${css}
常用写法：
封面：<div class="cover-art"><i></i><i></i><i></i></div><div class="cover-main"><div class="kicker">栏目标签</div><h1>标题</h1><p class="lead">副标题</p><div class="rule"></div></div><p class="meta">汇报人 · 日期</p>
要点页：<div class="kicker">01 栏目</div><h2>页标题</h2><div class="rule"></div><ul class="bullets"><li>要点</li></ul><div class="callout">一句话结论</div>
双栏：<div class="cols"><div class="col"><i class="col-bar"></i><h3>栏标题</h3><ul><li>要点</li></ul></div><div class="col"><i class="col-bar"></i><h3>栏标题</h3><ul><li>要点</li></ul></div></div>
表格：<table><thead><tr><th>列1</th></tr></thead><tbody><tr><td>值</td></tr></tbody></table>
图表：<div class="bars"><div class="bar"><b>120</b><i style="height:60%"></i><span>4 月</span></div></div>
大数字卡片：<div class="stats"><div class="stat"><b>720 人</b><span>月活跃用户</span><small>增长 5 倍</small></div></div>
图文：<div class="split"><ul class="bullets"><li>说明</li></ul><img src="data:image/png;base64,……" alt="说明"></div>
流程：<div class="steps"><div class="step"><b class="step-no">1</b><h4>第一步</h4><p>说明</p></div><i class="arrow"></i><div class="step"><b class="step-no">2</b><h4>第二步</h4><p>说明</p></div><i class="arrow"></i><div class="step"><b class="step-no">3</b><h4>第三步</h4><p>说明</p></div></div>
架构：<div class="arch"><div class="layer"><h4>应用层</h4><div class="layer-items"><span>智能问答</span><span>智能搜索</span></div></div><div class="layer"><h4>数据层</h4><div class="layer-items"><span>知识库</span><span>向量库</span></div></div></div>
对比：<div class="compare"><div class="cmp-head"><h5 class="cmp-label"></h5><div class="cmp-cells"><h5 class="cmp-cell">方案一</h5><h5 class="cmp-cell">本方案</h5></div></div><div class="cmp-row"><h5 class="cmp-label">查找方式</h5><div class="cmp-cells"><div class="cmp-cell">逐个翻找</div><div class="cmp-cell">一句话提问</div></div></div></div>
约束：每页正文不超过 200 个字；柱子不超过 8 根，每根的标签不超过 6 个字，height 是 0 到 100 的百分比，最大的一根写 100%。
流程不要写成用箭头连起来的一行文字，架构不要写成表格：用上面的结构。
chart 只能放同一单位、可以直接比较的数；单位不同的数字（分钟、百分比、人数）用大数字卡片分开呈现。
大数字要短（不超过 10 个字），长数字加 class="v-sm"。
必须完整闭合每个标签。最后一页也要有 </section>。`;

const FREE_DOCUMENT = (css: string): string => `你是报告排版设计师。系统给你一套样式，你直接写正文的 HTML。
输出纯文本，不要代码块标记，不要 JSON：每章是一个完整的 <section class="page" data-theme="navy" data-layout="flow" data-title="章标题">…</section>，章与章之间单独一行写 ${PAGE_MARKER}。
页内只写正文，不要写封面和目录，系统会生成，也会把正文自动分页为 A4。页面宽度 210mm，正文区左右各留 20mm。
只能用下面的标签和类名，不要写内联样式，不要引用任何外部图片或网址，图片只能用 data:image 形式：
${css}
常用写法：
章标题与小节：<h2>一章的标题</h2><h3>小节标题</h3>
段落与列表：<p>正文段落</p><ul class="bullets"><li>要点</li></ul><ol><li>步骤</li></ol>
表格：<table><thead><tr><th>列1</th></tr></thead><tbody><tr><td>值</td></tr></tbody></table>
插图：<figure><img src="data:image/png;base64,……" alt="说明"><figcaption class="caption">图题</figcaption></figure>
提示：<div class="callout">一句话提示</div>
约束：每段不超过 200 个字；表格不超过 8 列；章标题不超过 20 个字。
必须完整闭合每个标签。最后一章也要有 </section>。`;

const USER = (kind: PageKind): PromptMessage => ({
  role: 'user',
  content: kind === 'slides'
    ? '请做一份关于“{{topic}}”的汇报 PPT，面向{{audience}}，共 {{pages}} 页。{{requirements}}'
    : '请写一份关于“{{topic}}”的文档，面向{{audience}}，大约 {{words}} 字，分 {{chapters}} 章。{{requirements}}',
});

/**
 * The stylesheet a free-path prompt shows: everything a page is rendered with,
 * except the icon drawings themselves, which are long data URLs a model can do
 * nothing with. The prompt names the icon classes instead.
 */
const promptCss = (kind: PageKind): string => designSystemCss(kind, false);

/** The prompt sets, built from the design system that is actually in the code. */
export function promptSets(): PromptSets {
  return {
    service_version: SERVICE_VERSION,
    page_marker: PAGE_MARKER,
    sets: {
      'template-slides': {
        output: 'json',
        endpoint: '/v1/compose',
        field: 'content',
        placeholders: ['topic', 'audience', 'pages', 'requirements'],
        messages: [{ role: 'system', content: TEMPLATE_SLIDES }, USER('slides')],
      },
      'template-document': {
        output: 'json',
        endpoint: '/v1/compose',
        field: 'content',
        placeholders: ['topic', 'audience', 'words', 'chapters', 'requirements'],
        messages: [{ role: 'system', content: TEMPLATE_DOCUMENT }, USER('document')],
      },
      'free-slides': {
        output: 'html',
        endpoint: '/v1/sanitize',
        field: 'html',
        placeholders: ['topic', 'audience', 'pages', 'requirements'],
        messages: [{ role: 'system', content: FREE_SLIDES(promptCss('slides')) }, USER('slides')],
      },
      'free-document': {
        output: 'html',
        endpoint: '/v1/sanitize',
        field: 'html',
        placeholders: ['topic', 'audience', 'words', 'chapters', 'requirements'],
        messages: [{ role: 'system', content: FREE_DOCUMENT(promptCss('document')) }, USER('document')],
      },
    },
    design_system: {
      themes: [...THEMES],
      layouts: [...LAYOUTS],
      classes: [...DESIGN_CLASSES],
      css: { slides: promptCss('slides'), document: promptCss('document') },
    },
  };
}
