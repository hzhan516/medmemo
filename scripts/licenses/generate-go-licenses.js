#!/usr/bin/env node
const { spawn } = require('child_process');
const fs = require('fs');
const path = require('path');

const outPath = path.join(__dirname, 'go-licenses.md');
const rootDir = path.join(__dirname, '..', '..');

function runGoList() {
    return new Promise((resolve, reject) => {
        const proc = spawn('go', ['list', '-m', '-json', 'all'], {
            cwd: rootDir,
        });

        const modules = [];
        let buffer = '';
        let depth = 0;
        let inString = false;
        let escape = false;

        proc.stdout.on('data', (chunk) => {
            const text = chunk.toString('utf-8');
            for (const ch of text) {
                buffer += ch;
                if (escape) {
                    escape = false;
                    continue;
                }
                if (ch === '\\') {
                    escape = true;
                    continue;
                }
                if (ch === '"') {
                    inString = !inString;
                    continue;
                }
                if (inString) continue;
                if (ch === '{') {
                    depth++;
                } else if (ch === '}') {
                    depth--;
                    if (depth === 0) {
                        try {
                            const m = JSON.parse(buffer.trim());
                            if (m.Path && m.Version && !m.Main) {
                                modules.push(m);
                            }
                        } catch (e) {
                            console.error('Failed to parse module JSON:', buffer.slice(0, 200));
                        }
                        buffer = '';
                    }
                }
            }
        });

        let stderr = '';
        proc.stderr.on('data', (chunk) => {
            stderr += chunk.toString('utf-8');
        });

        proc.on('close', (code) => {
            if (code !== 0) {
                console.error(stderr);
                reject(new Error(`go list exited with code ${code}`));
            } else {
                resolve(modules);
            }
        });
    });
}

function findLicenseFile(dir) {
    const name = fs.readdirSync(dir).sort().find((n) => /^(licen[sc]e|copying|unlicense)/i.test(n));
    return name ? path.join(dir, name) : null;
}

// Order matters: MPL and LGPL texts mention the GPL, so they are matched first.
const LICENSE_MARKERS = [
    ['FTL OR GPL', /freetype license.*gnu general public license/],
    ['Apache-2.0', /apache license,? version 2\.0|apache-2\.0/],
    ['MPL-2.0', /mozilla public license,? version 2\.0|mpl-2\.0/],
    ['CC-BY-4.0', /creative commons attribution 4\.0/],
    ['AGPL', /gnu affero general public license/],
    ['LGPL', /gnu (lesser|library) general public license/],
    ['BSD-3-Clause', /bsd 3-clause|redistribution and use in source and binary forms.*neither the name/],
    ['BSD-2-Clause', /bsd 2-clause|redistribution and use in source and binary forms/],
    ['MIT', /mit license|permission is hereby granted, free of charge/],
    ['ISC', /isc license|permission to use, copy, modify, (and\/or|and) distribute this software/],
    ['GPL', /gnu general public license/],
];

function classifyLicense(text) {
    const normalized = text.toLowerCase().replace(/\s+/g, ' ');
    const match = LICENSE_MARKERS.find(([, marker]) => marker.test(normalized));
    return match ? match[0] : 'UNKNOWN';
}

function detectLicense(dir) {
    const file = findLicenseFile(dir);
    return file ? classifyLicense(fs.readFileSync(file, 'utf-8')) : 'UNKNOWN';
}

async function main() {
    const modules = await runGoList();
    const gopath = require('child_process').execSync('go env GOPATH', { encoding: 'utf-8', cwd: rootDir }).trim();
    const lines = [];

    for (const m of modules) {
        const modDir = m.Dir || path.join(gopath, 'pkg', 'mod', `${m.Path}@${m.Version}`);
        const license = fs.existsSync(modDir) ? detectLicense(modDir) : 'UNKNOWN';
        lines.push(`| ${m.Path} | ${m.Version} | ${license} |`);
    }

    fs.writeFileSync(outPath, lines.join('\n') + '\n');
    console.log(`Go licenses written to ${outPath} (${modules.length} modules).`);
}

if (require.main === module) {
    main().catch((err) => {
        console.error(err);
        process.exit(1);
    });
}

module.exports = { classifyLicense };
