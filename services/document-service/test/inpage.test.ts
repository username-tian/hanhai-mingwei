/**
 * The in-page functions are serialised and run in the browser on their own. A
 * helper declared next to them at module level is simply not there when they
 * run, and the page then fails with a ReferenceError deep inside a job. This
 * checks the exact text that would be sent: every name a function uses must be
 * declared inside it or be a browser/ECMAScript global.
 *
 * It also forbids timers and animation frames: callbacks scheduled from inside
 * a page whose own JavaScript is disabled never run, so awaiting one hangs.
 */
import ts from 'typescript';
import { describe, expect, it } from 'vitest';
import { pageBlocks } from '../src/inpage/blocks.js';
import { extractItems, iconImages, imagesToPng } from '../src/inpage/extract.js';
import { measurePage } from '../src/inpage/health.js';
import { paginateDocument } from '../src/inpage/paginate.js';

const GLOBALS = new Set([
  // ECMAScript
  'Array', 'ArrayBuffer', 'Boolean', 'DataView', 'Date', 'Error', 'Infinity', 'Int8Array', 'JSON', 'Map', 'Math', 'NaN', 'Number', 'Object', 'Promise', 'RegExp', 'Set', 'String', 'Symbol', 'TypeError', 'Uint8Array', 'undefined', 'globalThis',
  'parseInt', 'parseFloat', 'isNaN', 'isFinite', 'encodeURIComponent', 'decodeURIComponent',
  // Browser
  'document', 'window', 'navigator', 'getComputedStyle', 'Node', 'NodeFilter', 'NodeList', 'Element', 'HTMLElement', 'HTMLImageElement', 'HTMLTableElement', 'Image', 'Range', 'DOMRect', 'CSSStyleDeclaration', 'console', 'performance',
]);
/** Never fire in a page whose own JavaScript is disabled (measured). */
const NEVER_FIRES = ['setTimeout', 'setInterval', 'requestAnimationFrame', 'requestIdleCallback', 'queueMicrotask'];

const isPropertyName = (id: ts.Identifier, parent: ts.Node): boolean =>
  (ts.isPropertyAccessExpression(parent) && parent.name === id)
  || (ts.isPropertyAssignment(parent) && parent.name === id)
  || (ts.isMethodDeclaration(parent) && parent.name === id)
  || (ts.isBindingElement(parent) && parent.propertyName === id);

const bindName = (name: ts.BindingName, into: Set<string>): void => {
  if (ts.isIdentifier(name)) into.add(name.text);
  else if (ts.isObjectBindingPattern(name)) name.elements.forEach((element) => bindName(element.name, into));
  else {
    name.elements.forEach((element) => {
      if (element && ts.isBindingElement(element)) bindName(element.name, into);
    });
  }
};

/** Any of the in-page functions: only its source text is read here, so the signature does not matter. */
type InPageFunction = (...args: never[]) => unknown;

/** Names a function reads without declaring them and that are not globals. */
export function freeNames(fn: InPageFunction): string[] {
  const file = ts.createSourceFile('inpage.js', `(${fn.toString()})`, ts.ScriptTarget.Latest, false, ts.ScriptKind.JS);
  const used = new Set<string>();
  const declared = new Set<string>();
  // `createSourceFile` does not set parent pointers, so the parent travels with the walk.
  const walk = (node: ts.Node, parent: ts.Node | undefined): void => {
    if (ts.isIdentifier(node) && parent && !isPropertyName(node, parent)) used.add(node.text);
    if (ts.isParameter(node) || ts.isVariableDeclaration(node)) bindName(node.name, declared);
    if ((ts.isFunctionDeclaration(node) || ts.isFunctionExpression(node) || ts.isClassDeclaration(node) || ts.isClassExpression(node)) && node.name) declared.add(node.name.text);
    ts.forEachChild(node, (child) => walk(child, node));
  };
  walk(file, undefined);
  return [...used].filter((name) => !declared.has(name) && !GLOBALS.has(name)).sort();
}

describe('in-page functions', () => {
  const functions: Array<[string, InPageFunction]> = [
    ['measurePage', measurePage],
    ['extractItems', extractItems],
    ['iconImages', iconImages],
    ['imagesToPng', imagesToPng],
    ['pageBlocks', pageBlocks],
    ['paginateDocument', paginateDocument],
  ];

  it.each(functions)('%s is self-contained', (_name, fn) => {
    expect(freeNames(fn)).toEqual([]);
  });

  it('the checker itself sees a helper left at module level', () => {
    const helper = (): string => 'x';
    const leaky = (): string => helper();
    expect(freeNames(leaky)).toEqual(['helper']);
    expect(freeNames((): string => `${Math.max(1, 2)} ${[1].map((n) => n + 1).join(',')}`)).toEqual([]);
  });

  it.each(functions)('%s never waits on a timer or animation frame', (_name, fn) => {
    const source = fn.toString();
    const used = NEVER_FIRES.filter((name) => new RegExp(`\\b${name}\\b`).test(source));
    expect(used).toEqual([]);
  });
});
