#!/usr/bin/env node
// Every TODO/FIXME/HACK/BUG/XXX marker must name an owner and a GitHub issue,
// so agents can open, verify, and close the debt through `gh`.
const { execFileSync } = require('child_process');
const fs = require('fs');
const path = require('path');

const MARKER = /^\s*(?:\/\/|#|\/\*|\*)\s*(TODO|FIXME|HACK|BUG|XXX)\b/;
const VALID = /^\s*(?:\/\/|#|\/\*|\*)\s*(?:TODO|FIXME|HACK|BUG|XXX)\([\w.-]+\): .+\(#\d+\)(?:\s*\*\/)?\s*$/;
const SOURCE_EXT = /\.(go|ts|tsx|js|cjs|mjs|sh)$/;
const EXCLUDED = [/(^|\/)node_modules\//, /(^|\/)wailsjs\//, /^web\/dist\//, /^scripts\/check-todo-issues/, /^wire_gen\.go$/];

function findViolations(content) {
    const violations = [];
    content.split('\n').forEach((text, i) => {
        if (MARKER.test(text) && !VALID.test(text)) {
            violations.push({ line: i + 1, text: text.trim() });
        }
    });
    return violations;
}

function trackedSourceFiles(root) {
    const out = execFileSync('git', ['ls-files', '-z'], { cwd: root, encoding: 'utf-8' });
    return out.split('\0').filter((f) => SOURCE_EXT.test(f) && !EXCLUDED.some((re) => re.test(f)));
}

function main() {
    const root = path.join(__dirname, '..');
    let failed = false;
    for (const file of trackedSourceFiles(root)) {
        const full = path.join(root, file);
        if (!fs.existsSync(full)) continue;
        for (const v of findViolations(fs.readFileSync(full, 'utf-8'))) {
            console.error(`${file}:${v.line}: marker must match "TODO(<owner>): <desc> (#<issue>)": ${v.text}`);
            failed = true;
        }
    }
    if (failed) process.exit(1);
    console.log('TODO issue check passed.');
}

if (require.main === module) main();

module.exports = { findViolations };
