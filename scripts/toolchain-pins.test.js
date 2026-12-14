const test = require('node:test');
const assert = require('node:assert');
const { execFileSync } = require('child_process');
const fs = require('fs');
const path = require('path');

const root = path.join(__dirname, '..');
const BUILD_ENTRIES = ['Makefile', '.github/workflows', 'scripts/build', 'scripts/licenses'];

// go.mod is the only place allowed to name a Go version: a second pin goes
// stale and then refuses to load the module.
test('no build entry overrides the Go toolchain declared by go.mod', () => {
    const files = execFileSync('git', ['ls-files', ...BUILD_ENTRIES], { cwd: root, encoding: 'utf8' })
        .split('\n')
        .filter(Boolean);
    const pins = files.filter((file) =>
        /GOTOOLCHAIN\s*(\?=|=|:)\s*['"]?go\d/.test(fs.readFileSync(path.join(root, file), 'utf8')));
    assert.deepStrictEqual(pins, []);
});

// A floating tool version breaks the build as soon as upstream requires a newer
// Go than go.mod declares.
test('CI workflows install Go tools at a pinned version', () => {
    const files = execFileSync('git', ['ls-files', '.github/workflows'], { cwd: root, encoding: 'utf8' })
        .split('\n')
        .filter(Boolean);
    const floating = files.filter((file) =>
        /go install \S+@latest/.test(fs.readFileSync(path.join(root, file), 'utf8')));
    assert.deepStrictEqual(floating, []);
});
