/**
 * The design system stylesheet. This is the only CSS that ever reaches a page:
 * model-written <style> blocks and inline styles are stripped, so everything a
 * page can look like is defined here. The same text is handed to the free-path
 * model prompt, which is why it is one self-contained function.
 *
 * Everything a page draws is a flat shape the editable PowerPoint can draw too:
 * rectangles, rounded rectangles, circles and arrows, each in one solid colour.
 * Nothing is drawn with a gradient, a shadow, a translucent fill or a border on
 * a circle, because the export would have no shape for it. The two things that
 * are not shapes are the dot of a list item, which is a pseudo-element the
 * export draws as a small circle, and an icon, which is a mask the export
 * carries into the file as a small picture.
 */
import { DENSITY_SCALE, type Orientation, type PageKind } from './constants.js';
import { brandCss, type Brand } from './brand.js';
import { iconCss, iconNamesCss } from './icons.js';
import { themeNames, themes } from './themes.js';

/** A pixel size that follows the density setting. */
const k = (px: number): string => `calc(${px}px * var(--k))`;

const FONT_SANS =
  '"Microsoft YaHei", "PingFang SC", "Noto Sans CJK SC", "Noto Sans SC", "Source Han Sans SC", "WenQuanYi Micro Hei", sans-serif';
const FONT_SERIF =
  '"Noto Serif CJK SC", "Source Han Serif SC", "SimSun", "Songti SC", "Noto Sans CJK SC", "Microsoft YaHei", serif';

const themeSelectors = (name: (typeof themeNames)[number]): string[] =>
  name === 'navy' ? [':root', `html[data-theme='navy']`, `section.page[data-theme='navy']`] : [`html[data-theme='${name}']`, `section.page[data-theme='${name}']`];

const themeRules = (): string =>
  themeNames
    .map((name) => {
      const vars = Object.entries(themes[name].vars)
        .map(([key, value]) => `--${key}:${value};`)
        .join('');
      return `${themeSelectors(name).join(',\n')}{${vars}}`;
    })
    .join('\n');

// A page can override the document theme. Keep the text measures identical
// while changing the visual hierarchy with native, editable Office shapes.
const slideTheme = (name: 'navy' | 'dark'): string =>
  `html[data-kind='slides'] :is([data-theme='${name}'] section.page:not([data-theme]),section.page[data-theme='${name}'])`;

const PAGE_FRAME = `
section.page{position:relative;overflow:hidden;display:flex;flex-direction:column;width:1280px;height:720px;margin:0 auto 24px;background:var(--bg);color:var(--fg);page-break-after:always;break-after:page}
section.page:last-child{margin-bottom:0;page-break-after:auto;break-after:auto}
header.page-head{flex:none;display:flex;align-items:center;justify-content:space-between;gap:16px;height:56px;padding:0 72px;font-size:14px;color:var(--muted)}
header.page-head .page-head-title{overflow:hidden;white-space:nowrap;text-overflow:ellipsis}
div.page-body{flex:1 1 auto;min-height:0;display:flex;flex-direction:column;padding:0 72px 24px}
footer.page-foot{flex:none;display:flex;align-items:center;justify-content:flex-end;gap:16px;height:36px;padding:0 72px;font-size:14px;color:var(--muted)}
.page-num{font-variant-numeric:tabular-nums}
section.page.cover{background:var(--coverBg);color:var(--coverFg)}
section.page.cover div.page-body{padding:56px 96px;justify-content:center}`;

const BUSINESS = slideTheme('navy');
const TECH = slideTheme('dark');

const TYPOGRAPHY = `
.kicker{font-size:${k(18)};color:var(--accent);letter-spacing:2px;font-weight:700;margin-bottom:${k(12)}}
h1{font-size:${k(54)};line-height:1.2;font-weight:700}
h2{font-size:${k(38)};line-height:1.25;font-weight:700;margin-bottom:${k(10)}}
.lead{font-size:${k(22)};color:var(--muted);line-height:1.5;margin-bottom:${k(28)}}
.rule{flex:none;height:${k(4)};width:${k(72)};background:var(--accent);margin:${k(18)} 0 ${k(26)};border-radius:2px}
.meta{font-size:${k(18)};color:var(--muted)}
.cover .kicker{color:var(--coverMuted)}
/* The title keeps its size at every density, as the slide itself does: how many lines a title of a given length takes is then the same everywhere, which is what compose counts on. */
.cover h1{font-size:64px;text-wrap:balance}
.cover .lead{color:var(--coverMuted)}
/* A cover the system makes sets its title block low, with the meta line right under it: the discs hold the top right and the title the lower left. */
/* Nothing in that column is wider than 600px (the text starts 96px in), so it ends 24px left of the discs. */
.cover-main{margin:auto 0;position:relative;max-width:600px}
.cover .cover-main~.meta{margin-top:0;max-width:600px}
/* A title too long for two lines at that size is set smaller, in as wide a column as is left of the discs. */
.cover-main.long-title{max-width:624px}
.cover-main.long-title h1{font-size:48px}
.cover .cover-main.long-title~.meta{max-width:624px}
.cover .rule{background:var(--coverMuted)}
.cover .meta{font-size:${k(20)};margin-top:${k(40)}}
/* Real shapes stay editable in PowerPoint. The artwork stays clear of the text column. */
/* All three stay inside the page: the health check reports anything reaching past the page as cut off. */
.cover-art{position:absolute;right:0;top:0;width:640px;height:640px;display:block}
.cover-art i{position:absolute;display:block;border-radius:50%;background:var(--coverArt)}
.cover-art i:nth-child(1){right:40px;top:60px;width:520px;height:520px}
.cover-art i:nth-child(2){right:0;top:0;width:300px;height:300px;background:var(--coverArt2)}
.cover-art i:nth-child(3){right:300px;top:430px;width:150px;height:150px;background:var(--coverArt3)}
${BUSINESS}.cover{background:var(--card);color:var(--fg)}
${BUSINESS}.cover .kicker{color:var(--coverBg)}
${BUSINESS}.cover .lead,${BUSINESS}.cover .meta{color:var(--fg)}
${BUSINESS}.cover .rule{width:112px;background:var(--accent);border-radius:0}
${BUSINESS} .cover-art i{border-radius:0}
${BUSINESS} .cover-art i:nth-child(1){right:0;top:0;width:408px;height:640px;background:var(--coverBg)}
${BUSINESS} .cover-art i:nth-child(2){right:184px;top:120px;width:344px;height:344px;background:var(--accent-2)}
${BUSINESS} .cover-art i:nth-child(3){right:112px;top:374px;width:162px;height:162px;background:var(--coverMuted)}
${TECH} .cover-art i:nth-child(1){right:72px;top:104px;width:472px;height:472px;background:var(--coverArt3)}
${TECH} .cover-art i:nth-child(2){right:108px;top:140px;width:400px;height:400px;background:var(--coverBg)}
${TECH} .cover-art i:nth-child(3){right:124px;top:144px;width:82px;height:82px;background:var(--accent)}`;

/**
 * A page of points gives its list the room between the title and the conclusion:
 * a short list sits in the middle of it instead of under the title with a void
 * below. A list that does not fit has no room to share, so an overflowing page
 * is laid out exactly as it was.
 */
const BULLETS = `
ul.bullets{list-style:none;display:flex;flex-direction:column;gap:${k(18)};margin:auto 0}
ul.bullets li{font-size:${k(24)};line-height:1.5;padding-left:${k(30)};position:relative}
ul.bullets li::before{content:"";position:absolute;left:0;top:${k(15)};width:${k(10)};height:${k(10)};border-radius:50%;background:var(--accent-2)}
ul.bullets.lead-in{gap:${k(8)};margin:0 0 ${k(18)}}
ul.bullets.lead-in li{font-size:${k(20)};line-height:1.45;padding-left:${k(26)}}
ul.bullets.lead-in li::before{top:${k(11)};width:${k(8)};height:${k(8)}}
.callout{margin-top:auto;background:var(--card);border-left:${k(5)} solid var(--accent);padding:${k(16)} ${k(22)};font-size:${k(20)};line-height:1.5;border-radius:0 ${k(8)} ${k(8)} 0}`;

/**
 * Groups side by side. Each card opens with a short bar in one of the three
 * accents, so cards beside each other are not all one colour. The bar takes the
 * room of the padding and the margin above it and under the heading: a column is
 * as tall as it was, which is what the layout estimate in compose counts on.
 */
const COLUMNS = `
.cols{display:grid;grid-template-columns:repeat(auto-fit,minmax(0,1fr));gap:${k(28)};flex:1;min-height:0}
.col{background:var(--card);border:1px solid var(--line);border-radius:${k(12)};padding:${k(12)} ${k(26)} ${k(22)}}
.col-bar{display:block;width:${k(40)};height:${k(4)};border-radius:${k(2)};background:var(--accent-2);margin-bottom:${k(6)}}
.col:nth-child(3n+2) .col-bar{background:var(--accent-3)}
.col:nth-child(3n) .col-bar{background:var(--accent)}
.col h3{font-size:${k(24)};color:var(--accent);margin-bottom:${k(14)}}
.col ul{list-style:none;padding-left:0}
.col li{font-size:${k(20)};line-height:1.5;margin-bottom:${k(10)};padding-left:${k(22)};position:relative;list-style:none}
.col li::before{content:"";position:absolute;left:0;top:${k(12)};width:${k(8)};height:${k(8)};border-radius:50%;background:var(--accent-2)}`;

const TABLE = `
table{width:100%;border-collapse:collapse;font-size:${k(20)};line-height:1.4}
th{background:var(--accent);color:var(--on-accent);text-align:left;padding:${k(12)} ${k(16)};font-weight:700}
td{padding:${k(12)} ${k(16)};border-bottom:1px solid var(--line)}
tbody tr:nth-child(even) td{background:var(--card)}`;

const IMAGE_TEXT = `
/* The one row gets a definite height, so the picture's "max-height: 100%" is the room there is, not the picture's own height. */
.split{display:grid;grid-template-columns:1.1fr 1fr;grid-template-rows:minmax(0,1fr);gap:${k(40)};flex:1;min-height:0;align-items:center}
.split img{display:block;width:100%;max-height:100%;object-fit:contain;border-radius:${k(12)}}`;

/** Fixed chart geometry: the axis labels sit below the baseline in their own band. */
const CHART = `
.bars{flex:1;display:flex;align-items:flex-end;gap:${k(44)};padding:${k(20)} ${k(30)} ${k(46)};border-bottom:2px solid var(--line);position:relative;min-height:0;margin-bottom:${k(52)}}
.bar{flex:1;display:flex;flex-direction:column;justify-content:flex-end;align-items:center;height:100%}
.bar i{display:block;width:70%;background:var(--accent-2);border-radius:${k(6)} ${k(6)} 0 0}
.bar b{font-size:${k(22)};margin-bottom:${k(8)}}
.bar span{position:absolute;bottom:${k(-40)};font-size:${k(18)};color:var(--muted);white-space:nowrap}`;

/**
 * Big-number cards: figures with different units get one card each instead of one shared axis.
 * At most four per row: the 260px minimum is not scaled by density, so the card width
 * compose estimates from (what a value of up to ten characters needs) holds at every density.
 */
const CARDS = `
.stats{display:grid;grid-template-columns:repeat(auto-fit,minmax(260px,1fr));gap:${k(24)};flex:1;align-content:center}
.stat{background:var(--card);border:1px solid var(--line);border-radius:${k(12)};padding:${k(30)} ${k(22)};text-align:center}
${BUSINESS} .stat{border-radius:0;text-align:left;border-top:4px solid var(--accent);padding-top:calc(${k(30)} - 3px)}
${BUSINESS} .stat:nth-child(3n+2){border-top-color:var(--accent-2)}
${BUSINESS} .stat:nth-child(3n){border-top-color:var(--accent-3)}
.stat b{display:block;font-size:${k(60)};line-height:1.15;color:var(--accent);white-space:nowrap}
.stat b.v-lg{font-size:${k(60)}}
.stat b.v-md{font-size:${k(44)}}
/* The smallest size wraps; balanced, so a six-character phrase breaks three and three, not five and one. */
.stat b.v-sm{font-size:${k(34)};white-space:normal;text-wrap:balance;line-height:1.2}
/* The figures of cards side by side take the three accents in turn, so a row of cards is not all one colour. */
.stat:nth-child(3n+2) b{color:var(--accent-2)}
.stat:nth-child(3n) b{color:var(--accent-3)}
.stat span{display:block;font-size:${k(20)};margin-top:${k(6)}}
.stat small{display:block;font-size:${k(16)};color:var(--muted);margin-top:${k(6)}}
/* An icon a card was given sits above its figure. */
.stat .ico{display:block;width:${k(28)};height:${k(28)};margin:0 auto ${k(6)};color:var(--accent-2)}
.col .ico{color:var(--accent-2);margin-right:${k(6)}}`;

/**
 * A process: its steps as cards in a row, a numbered node in each and an arrow
 * between two. A timeline: the same steps down the page, each on a node of a rail,
 * with the time or the phase it falls in. The rail is a real element and stops at
 * the last node; the arrow is one flat shape.
 *
 * Text is never centred inside a box that is taller than its lines: a node is a
 * fixed-height line with padding, so what the export places is where the browser
 * put it.
 */
const STEPS = `
.steps{display:flex;align-items:stretch;gap:${k(12)};min-height:${k(240)};margin:auto 0}
.steps.vertical{flex-direction:column;justify-content:center;gap:0}
.steps .step{flex:1 1 0;min-width:0;position:relative;display:flex;flex-direction:column;align-items:flex-start;justify-content:center;gap:${k(8)};background:var(--card);border:1px solid var(--line);border-radius:${k(12)};padding:${k(18)} ${k(16)}}
.steps .arrow{flex:none;align-self:center;display:block;width:${k(20)};height:${k(14)};background:var(--accent-2);clip-path:polygon(0 36%,58% 36%,58% 0,100% 50%,58% 100%,58% 64%,0 64%)}
.step-no{flex:none;display:block;width:${k(34)};height:${k(34)};padding:${k(8)} 0;border-radius:50%;background:var(--accent);color:var(--on-accent);font-size:${k(15)};line-height:${k(18)};font-weight:700;text-align:center}
.step-no .ico{display:block;width:${k(18)};height:${k(18)};margin:0 auto}
.step-label{display:block;font-size:${k(14)};line-height:${k(20)};color:var(--muted)}
.steps .step h4{font-size:${k(20)};line-height:1.3}
.steps .step p{font-size:${k(16)};line-height:1.5;color:var(--muted)}
/* Down a timeline the time or the phase and the name share a line above the description, so six steps of a line each still fill no more than a page. */
.steps.vertical .step{flex-direction:row;align-items:flex-start;justify-content:flex-start;gap:${k(14)};background:none;border:0;border-radius:0;padding:${k(10)} ${k(8)}}
.steps.vertical .step-no{width:${k(50)};height:${k(50)};padding:${k(16)} 0;font-size:${k(17)};line-height:${k(18)}}
.steps.vertical .track{position:absolute;display:block;left:${k(32)};width:${k(2)};top:${k(60)};bottom:${k(-10)};background:var(--line)}
.steps.vertical .step:last-child .track{display:none}
.step-body{flex:1 1 0;min-width:0;display:flex;flex-flow:row wrap;align-items:baseline;gap:${k(4)} ${k(10)}}
.step-body .step-label,.step-body h4{flex:0 1 auto}
.step-body p{flex:1 0 100%}`;

/** An architecture: its layers one above the other, each a named band with what it holds beside the name. */
const ARCHITECTURE = `
.arch{display:flex;flex-direction:column;justify-content:center;gap:${k(10)};flex:1;min-height:0;margin-top:${k(8)}}
.arch .layer{display:flex;align-items:center;gap:${k(12)}}
.arch .layer h4{flex:none;display:block;width:${k(150)};padding:${k(10)} ${k(8)};border-radius:${k(8)};background:var(--accent);color:var(--on-accent);font-size:${k(17)};line-height:${k(24)};text-align:center}
.arch .layer:nth-child(even) h4{background:var(--accent-2);color:var(--on-accent-2,var(--on-accent))}
/* A layer's icon sits above its name, on a line of its own: text beside an icon cannot be placed in the editable file as the browser laid it out when it wraps. */
.arch .layer h4 .ico{display:block;width:${k(18)};height:${k(18)};margin:0 auto ${k(4)}}
.arch .layer-items{flex:1 1 0;min-width:0;display:flex;flex-wrap:wrap;gap:${k(8)}}
.arch .layer-items span{flex:1 1 auto;display:block;min-width:${k(96)};padding:${k(10)} ${k(12)};border:1px solid var(--line);border-radius:${k(8)};background:var(--card);font-size:${k(16)};line-height:${k(22.4)};text-align:center}`;

/**
 * A comparison: one row for each point compared, its name at the left and what
 * each side says of it beside it. The last side is the one the page is making for:
 * it is the one outlined in the accent.
 */
const COMPARE = `
.compare{display:flex;flex-direction:column;justify-content:center;gap:${k(8)};flex:1;min-height:0;margin-top:${k(6)}}
.cmp-head,.cmp-row{display:flex;align-items:center;gap:${k(10)}}
.cmp-label{flex:0 0 19%;min-width:0;display:block;margin:0;font-size:${k(16)};line-height:1.4;font-weight:400;color:var(--muted)}
.cmp-row .cmp-label{color:var(--fg);font-weight:700}
.cmp-cells{flex:1 1 0;min-width:0;display:flex;gap:${k(10)}}
.cmp-cell{flex:1 1 0;min-width:0;display:block;margin:0;padding:${k(10)} ${k(14)};border:1px solid var(--line);border-radius:${k(8)};background:var(--card);font-size:${k(17)};line-height:1.45}
.compare .cmp-head .cmp-cell{padding:0 ${k(14)};border:0;border-radius:0;background:none;font-size:${k(16)};color:var(--accent)}
.cmp-cell:last-child{border-color:var(--accent-2);background:var(--bg)}
.cmp-head .cmp-cell:last-child{color:var(--accent-2);font-weight:700}`;

const TOC = `
/* The contents heading is a page title; the class is named so the heading can be told apart from the listed entries. */
.toc-heading{margin-bottom:${k(10)}}
ul.toc{list-style:none;display:grid;grid-template-columns:1fr 1fr;gap:${k(14)} ${k(56)};align-content:center;flex:1;min-height:0;margin-top:${k(8)}}
ul.toc.single{grid-template-columns:1fr}
li.toc-item{display:flex;align-items:baseline;gap:${k(12)};font-size:${k(22)};line-height:1.5;min-width:0}
.toc-text{overflow:hidden;white-space:nowrap;text-overflow:ellipsis;min-width:0}
li.toc-item.toc-l2 .toc-text{padding-left:1.6em}
.toc-dots{flex:1;border-bottom:2px dotted var(--line);position:relative;top:${k(-5)}}
.toc-page{color:var(--muted);min-width:${k(24)};text-align:right;font-variant-numeric:tabular-nums}`;

const DOCUMENT = `
html[data-kind='document'] body{background:var(--bg)}
/* --fit is the size of the type a document is printed with: 1 as it was laid out, and what the renderer sets when asked to print a document as exactly a number of pages. */
html[data-kind='document'] section.page{width:210mm;height:297mm;font-size:calc(16px * var(--fit,1));line-height:1.8;margin:0 auto}
html[data-kind='document'] header.page-head{height:14mm;padding:0 20mm;border-bottom:1px solid var(--line)}
html[data-kind='document'] div.page-body{display:block;flex:none;overflow:hidden;padding:8mm 20mm}
/* The body grows to its content; the auto margin keeps the footer at the bottom of the page however short the text is. */
html[data-kind='document'] footer.page-foot{height:14mm;margin-top:auto;padding:0 20mm;border-top:1px solid var(--line);justify-content:space-between}
html[data-kind='document'] section.page.cover div.page-body{padding:60mm 24mm 30mm;justify-content:flex-start}
html[data-kind='document'] h1{font-size:${k(30)};line-height:1.35;margin:0 0 ${k(18)}}
html[data-kind='document'] h2{font-size:${k(22)};line-height:1.4;margin:${k(28)} 0 ${k(12)};color:var(--accent)}
html[data-kind='document'] h3{font-size:${k(18)};line-height:1.4;margin:${k(20)} 0 ${k(8)}}
html[data-kind='document'] p{margin:0 0 ${k(12)};text-indent:2em}
html[data-kind='document'] p.noindent,html[data-kind='document'] p.lead,html[data-kind='document'] p.caption,html[data-kind='document'] p.sub{text-indent:0}
html[data-kind='document'] ul,html[data-kind='document'] ol{margin:0 0 ${k(12)} 2em}
html[data-kind='document'] li{margin-bottom:${k(4)}}
html[data-kind='document'] ul.bullets{display:block}
html[data-kind='document'] ul.bullets li{font-size:inherit;line-height:inherit;padding-left:1.6em;margin-bottom:${k(4)}}
html[data-kind='document'] ul.bullets li::before{top:0.72em;width:0.42em;height:0.42em}
html[data-kind='document'] ul.bullets.lead-in{gap:0}
html[data-kind='document'] ul.bullets.lead-in li{font-size:inherit}
html[data-kind='document'] .callout{margin:${k(8)} 0 ${k(16)};font-size:inherit;border-left-width:${k(4)};padding:${k(10)} ${k(16)}}
html[data-kind='document'] table{font-size:${k(14)};margin:${k(8)} 0 ${k(16)}}
html[data-kind='document'] th,html[data-kind='document'] td{padding:${k(6)} ${k(10)}}
html[data-kind='document'] img{max-width:100%;border-radius:${k(6)};margin:${k(8)} auto}
html[data-kind='document'] .caption{text-align:center;color:var(--muted);font-size:${k(14)};text-indent:0}
.doccover{text-align:center}
.doccover h1{font-size:${k(36)};line-height:1.35}
.doccover .sub{color:var(--muted);font-size:${k(18)};margin-top:${k(10)}}
html[data-kind='document'] ul.toc{display:grid;grid-template-columns:1fr;gap:${k(8)};align-content:start;margin-top:${k(8)}}
html[data-kind='document'] li.toc-item{font-size:inherit;line-height:1.6}
html[data-kind='document'] .toc-page{min-width:2.2em}`;

/**
 * Before pagination (the compose output) a document flows: cover and contents
 * are full pages, the body is one continuous sheet. The paginator replaces the
 * flow sections with real A4 pages and marks the document as paginated.
 */
const DOCUMENT_FLOW = `
html[data-kind='document']:not([data-paginated='true']) section.page[data-layout='flow']{height:auto;min-height:0;overflow:visible;page-break-after:auto;break-after:auto}
html[data-kind='document']:not([data-paginated='true']) section.page[data-layout='flow']:last-of-type{min-height:calc(297mm - 28mm)}
html[data-kind='document']:not([data-paginated='true']) section.page[data-layout='flow'] div.page-body{overflow:visible}`;

/**
 * A4 turned: the same page the other way round, 297mm by 210mm. The running
 * header, the footer and the side margins keep their places against the edges
 * they belong to, so the body is wider and shorter than on a portrait page.
 */
const DOCUMENT_LANDSCAPE = `
html[data-kind='document'][data-orientation='landscape'] section.page{width:297mm;height:210mm}
html[data-kind='document'][data-orientation='landscape']:not([data-paginated='true']) section.page[data-layout='flow']:last-of-type{min-height:calc(210mm - 28mm)}`;

/** One rule per density; compose reads the same factors to estimate what fits on a page. */
const densityRules = (): string => Object.entries(DENSITY_SCALE).map(([name, factor]) => `html[data-density='${name}']{--k:${factor}}`).join('\n');

const PRINT = (kind: PageKind, orientation: Orientation): string =>
  kind === 'document'
    ? `
@page{size:A4${orientation === 'landscape' ? ' landscape' : ''};margin:0}
@media print{html,body{background:#fff}section.page{margin:0}}`
    : `
@page{size:1280px 720px;margin:0}
@media print{html,body{background:#fff}section.page{margin:0}}`;

/** Plain HTML a model may write without any class: kept readable rather than reset to nothing. */
const GENERIC = `
h4{font-size:${k(22)};line-height:1.3;font-weight:700}
h5{font-size:${k(20)};line-height:1.3;font-weight:700}
h6{font-size:${k(18)};line-height:1.3;font-weight:700}
ul:not([class]),ol:not([class]){padding-left:1.5em}
blockquote{border-left:3px solid var(--line);padding:4px 14px;color:var(--muted);margin:8px 0}
code{font-family:ui-monospace,Consolas,"Courier New",monospace;font-size:.92em;background:var(--card);padding:1px 5px;border-radius:4px}
hr{border:0;border-top:1px solid var(--line);margin:12px 0}
a{color:var(--accent)}`;

/**
 * The complete stylesheet for one document kind. A stylesheet handed to a model names the icons and leaves their drawings out: the drawings are long, and a model only needs the class names.
 * A brand's colours come last, so they win over every theme's wherever a theme is named.
 * A document asked for in landscape gets its page turned.
 */
export function designSystemCss(kind: PageKind = 'slides', icons: boolean = true, brand?: Brand, orientation: Orientation = 'portrait'): string {
  return [
    '*{box-sizing:border-box;margin:0;padding:0}',
    `:root{--k:${DENSITY_SCALE.normal};--font-body:${FONT_SANS};--font-heading:${FONT_SANS}}`,
    `html[data-fonts='serif']{--font-body:${FONT_SERIF};--font-heading:${FONT_SERIF}}`,
    densityRules(),
    themeRules(),
    'html,body{background:#e9ecf1}',
    'body{margin:0;font-family:var(--font-body);-webkit-font-smoothing:antialiased}',
    'h1,h2,h3,h4,h5,h6{font-family:var(--font-heading)}',
    PAGE_FRAME,
    TYPOGRAPHY,
    GENERIC,
    BULLETS,
    COLUMNS,
    TABLE,
    IMAGE_TEXT,
    CHART,
    CARDS,
    STEPS,
    ARCHITECTURE,
    COMPARE,
    TOC,
    DOCUMENT,
    DOCUMENT_FLOW,
    // The turned page comes after the page rules it narrows, and only where a document is turned.
    ...(kind === 'document' && orientation === 'landscape' ? [DOCUMENT_LANDSCAPE] : []),
    // The document rules come last of the page rules on purpose: they narrow several of the ones above to A4 pages.
    icons ? iconCss() : iconNamesCss(),
    PRINT(kind, kind === 'document' ? orientation : 'portrait'),
    // Last of all, so that it wins over every theme wherever the theme is named.
    ...(brand ? [brandCss(brand)] : []),
  ].join('\n');
}
