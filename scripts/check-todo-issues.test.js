const test = require('node:test');
const assert = require('node:assert');
const { findViolations } = require('./check-todo-issues');

test('accepts a marker with owner and trailing issue reference', () => {
    assert.deepStrictEqual(findViolations('// TODO(doyle): add cycle check (#281)\n'), []);
});

test('accepts every marker keyword and comment style', () => {
    const src = [
        '# FIXME(doyle): quote path (#1)',
        '/* HACK(doyle): retry once (#2) */',
        ' * XXX(doyle): revisit (#3)',
        '// BUG(doyle): off by one (#4)',
    ].join('\n');
    assert.deepStrictEqual(findViolations(src), []);
});

test('rejects legacy local issue numbers', () => {
    const v = findViolations('\t// TODO(作者): 接入 Kùzǔ Go 绑定 [Issue#016]\n');
    assert.strictEqual(v.length, 1);
    assert.strictEqual(v[0].line, 1);
});

test('rejects a marker without owner or issue', () => {
    assert.strictEqual(findViolations('// TODO: later\n// FIXME fix this\n').length, 2);
});

test('ignores keywords that are not comment markers', () => {
    const src = [
        'if a.ctx == context.TODO() {',
        'fmt.Printf("[ONNX Engine] BUG: pipeline set\\n")',
        '// 见 M04 TODO(#40) 的展示策略',
    ].join('\n');
    assert.deepStrictEqual(findViolations(src), []);
});
