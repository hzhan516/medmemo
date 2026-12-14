const fs = require('fs');
const os = require('os');
const path = require('path');
const crypto = require('crypto');
const { spawnSync } = require('child_process');

const root = path.join(__dirname, '..', '..');

function tempDir(t) {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'release-test-'));
    t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
    return dir;
}

// Puts fake-gh.sh on PATH as `gh` and returns helpers that define API replies.
function fakeGitHub(t) {
    const dir = tempDir(t);
    fs.copyFileSync(path.join(__dirname, 'fake-gh.sh'), path.join(dir, 'gh'));
    fs.chmodSync(path.join(dir, 'gh'), 0o755);
    const fileFor = (apiPath) => path.join(dir, apiPath.replace(/\//g, '__'));
    return {
        env: { ...process.env, PATH: `${dir}${path.delimiter}${process.env.PATH}`, FAKE_GH_DIR: dir },
        reply: (apiPath, body) => fs.writeFileSync(fileFor(apiPath), Buffer.isBuffer(body) ? body : JSON.stringify(body)),
        calls: () => fs.readFileSync(path.join(dir, 'calls.log'), 'utf8'),
    };
}

function run(script, args, options = {}) {
    return spawnSync('bash', [path.join(root, script), ...args], { encoding: 'utf8', cwd: root, ...options });
}

function sha256(data) {
    return crypto.createHash('sha256').update(data).digest('hex');
}

function installerNames(tag) {
    const manifest = require('../build/release-assets-manifest.json');
    return manifest.assets.map((asset) => asset.name.replace('${VERSION}', tag));
}

// Writes the six installers plus checksums.txt the way a release directory holds them.
function writeAssets(dir, tag) {
    const sums = installerNames(tag).map((name) => {
        fs.writeFileSync(path.join(dir, name), `installer ${name}`);
        return `${sha256(`installer ${name}`)}  ${name}`;
    });
    fs.writeFileSync(path.join(dir, 'checksums.txt'), `${sums.join('\n')}\n`);
    return dir;
}

module.exports = { root, tempDir, fakeGitHub, run, sha256, installerNames, writeAssets };
