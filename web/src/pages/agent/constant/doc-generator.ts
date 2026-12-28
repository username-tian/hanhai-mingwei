/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

// What the Document Generator node is configured with. It is what the server
// reads: a request and content, the format, the layout path, and for a
// template the uploaded file to fill.

/** The file the document is made as. Auto reads the request and the content.
 *  A deck of page pictures (`pptx-images`) is a format of its own, made as a
 *  file under the name and the type of any other deck. A spreadsheet is not
 *  made from content: it is only ever a filled template that is kept as it
 *  is. */
export enum DocGeneratorOutputFormat {
  Auto = 'auto',
  Pdf = 'pdf',
  Docx = 'docx',
  Pptx = 'pptx',
  PptxImages = 'pptx-images',
  Txt = 'txt',
  Markdown = 'markdown',
  Html = 'html',
  Template = 'template',
}

export const DocGeneratorFormatOptions = [
  {
    label: 'flow.docGeneratorFormatAuto',
    value: DocGeneratorOutputFormat.Auto,
  },
  { label: 'flow.docGeneratorFormatPdf', value: DocGeneratorOutputFormat.Pdf },
  {
    label: 'flow.docGeneratorFormatDocx',
    value: DocGeneratorOutputFormat.Docx,
  },
  {
    label: 'flow.docGeneratorFormatPptx',
    value: DocGeneratorOutputFormat.Pptx,
  },
  {
    label: 'flow.docGeneratorFormatPptxImages',
    value: DocGeneratorOutputFormat.PptxImages,
  },
  { label: 'flow.docGeneratorFormatTxt', value: DocGeneratorOutputFormat.Txt },
  {
    label: 'flow.docGeneratorFormatMarkdown',
    value: DocGeneratorOutputFormat.Markdown,
  },
  {
    label: 'flow.docGeneratorFormatHtml',
    value: DocGeneratorOutputFormat.Html,
  },
  {
    label: 'flow.docGeneratorFormatTemplate',
    value: DocGeneratorOutputFormat.Template,
  },
];

/** How the content comes by its layout. */
export enum DocGeneratorPath {
  Template = 'template',
  Free = 'free',
  Markdown = 'markdown',
}

export const DocGeneratorPathOptions = [
  { label: 'flow.docGeneratorPathTemplate', value: DocGeneratorPath.Template },
  { label: 'flow.docGeneratorPathFree', value: DocGeneratorPath.Free },
  { label: 'flow.docGeneratorPathMarkdown', value: DocGeneratorPath.Markdown },
];

/** Slides or a text document. The empty value is decided by the format. */
export enum DocGeneratorKind {
  Auto = '',
  Slides = 'slides',
  Document = 'document',
}

export const DocGeneratorKindOptions = [
  { label: 'flow.docGeneratorKindAuto', value: DocGeneratorKind.Auto },
  { label: 'flow.docGeneratorKindSlides', value: DocGeneratorKind.Slides },
  { label: 'flow.docGeneratorKindDocument', value: DocGeneratorKind.Document },
];
