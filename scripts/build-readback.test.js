const test = require('node:test');
const assert = require('node:assert');
const { execFileSync } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const script = path.join(__dirname, 'build', 'build-readback.sh');

// Stand-ins for git and go: the real ones would fetch and compile old releases.
const FAKE_GIT = `#!/bin/sh
case "$*" in
  "rev-parse --show-toplevel") echo "$FAKE_ROOT" ;;
  *"v1.1.3^{commit}") echo ccbc31e197d4b26933b926f584ed2f47947deb08 ;;
  *"v1.1.10-rc.13^{commit}") echo b1e7a763cdaad2d16271dde627ec8ad75fc8afb2 ;;
  *" archive "*) tar -cf - -T /dev/null ;;
esac
`;
const FAKE_GO = `#!/bin/sh
if [ "$1" = env ]; then echo linux; exit 0; fi
while [ "$1" != -o ]; do shift; done
mkdir -p "$(dirname "$2")" && echo reader > "$2"
`;

test('readers are written to a relative output directory of the caller', { skip: process.platform === 'win32' }, (t) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'readback-'));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    fs.mkdirSync(path.join(dir, 'bin'));
    fs.writeFileSync(path.join(dir, 'bin', 'git'), FAKE_GIT, { mode: 0o755 });
    fs.writeFileSync(path.join(dir, 'bin', 'go'), FAKE_GO, { mode: 0o755 });
    fs.writeFileSync(path.join(dir, 'driver.go'), 'package main\n');

    execFileSync('bash', [script, 'out/readers', 'driver.go'], {
        cwd: dir,
        env: { ...process.env, FAKE_ROOT: dir, PATH: `${path.join(dir, 'bin')}${path.delimiter}${process.env.PATH}` },
        stdio: 'pipe',
    });

    const manifest = JSON.parse(fs.readFileSync(path.join(dir, 'out', 'readers', 'manifest.json'), 'utf8'));
    assert.strictEqual(manifest.length, 2);
    for (const reader of manifest) {
        assert.ok(fs.existsSync(path.join(dir, 'out', 'readers', reader.file)), reader.file);
    }
});
