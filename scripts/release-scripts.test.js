const test = require('node:test');
const assert = require('node:assert');
const fs = require('fs');
const path = require('path');
const { execFileSync, spawnSync } = require('child_process');
const { root, tempDir, fakeGitHub, run, writeAssets, installerNames } = require('./testdata/release-fixtures');

const TAG = 'v1.1.10';
const RC_TAG = 'v1.1.10-rc.1';
const VERIFY = 'scripts/build/verify-release-assets.sh';
const API = 'scripts/build/release-api.sh';
const RC = 'scripts/build/rc-tag.sh';

test('asset check accepts six installers covered once each by checksums.txt', (t) => {
    const dir = writeAssets(tempDir(t), TAG);
    const result = run(VERIFY, [dir, TAG]);
    assert.strictEqual(result.status, 0, result.stdout + result.stderr);
});

test('asset check refuses to guess the version from file names', (t) => {
    const dir = writeAssets(tempDir(t), TAG);
    assert.notStrictEqual(run(VERIFY, [dir]).status, 0);
});

const BROKEN = {
    'a missing checksum line': (lines) => lines.slice(1),
    'a duplicated checksum line': (lines) => [...lines.slice(0, 5), lines[0]],
    'a path in a checksum line': (lines) => [lines[0].replace('  ', '  ../'), ...lines.slice(1)],
    'a wrong digest': (lines) => [lines[0].replace(/^./, (c) => (c === '0' ? '1' : '0')), ...lines.slice(1)],
};
for (const [name, mutate] of Object.entries(BROKEN)) {
    test(`asset check rejects ${name}`, (t) => {
        const dir = writeAssets(tempDir(t), TAG);
        const file = path.join(dir, 'checksums.txt');
        const lines = fs.readFileSync(file, 'utf8').trim().split('\n');
        fs.writeFileSync(file, `${mutate(lines).join('\n')}\n`);
        assert.notStrictEqual(run(VERIFY, [dir, TAG]).status, 0);
    });
}

test('release lookup returns the only release for a tag, drafts included', (t) => {
    const gh = fakeGitHub(t);
    gh.reply('repos/o/r/releases', [{ id: 7, tag_name: TAG, draft: true }, { id: 8, tag_name: 'v1.1.9' }]);
    const result = run(API, ['release-id', 'o/r', TAG], { env: gh.env });
    assert.strictEqual(result.stdout.trim(), '7', result.stderr);
});

test('release lookup reports absent and duplicate releases differently', (t) => {
    const gh = fakeGitHub(t);
    gh.reply('repos/o/r/releases', [{ id: 7, tag_name: TAG }, { id: 9, tag_name: TAG }]);
    assert.strictEqual(run(API, ['release-id', 'o/r', TAG], { env: gh.env }).status, 1);
    assert.strictEqual(run(API, ['release-id', 'o/r', 'v2.0.0'], { env: gh.env }).status, 3);
});

test('release lookup fails closed when the listing cannot be read', (t) => {
    const gh = fakeGitHub(t);
    assert.strictEqual(run(API, ['release-id', 'o/r', TAG], { env: gh.env }).status, 1);
});

test('tag resolution follows lightweight and annotated tags to the commit', (t) => {
    const gh = fakeGitHub(t);
    gh.reply('repos/o/r/git/ref/tags/light', { object: { type: 'commit', sha: 'aaa' } });
    gh.reply('repos/o/r/git/ref/tags/noted', { object: { type: 'tag', sha: 'ttt' } });
    gh.reply('repos/o/r/git/tags/ttt', { object: { type: 'commit', sha: 'bbb' } });
    assert.strictEqual(run(API, ['resolve-tag', 'o/r', 'light'], { env: gh.env }).stdout.trim(), 'aaa');
    assert.strictEqual(run(API, ['resolve-tag', 'o/r', 'noted'], { env: gh.env }).stdout.trim(), 'bbb');
});

test('asset download goes by asset ID and rejects unsafe names', (t) => {
    const gh = fakeGitHub(t);
    gh.reply('repos/o/r/releases/7/assets', [{ id: 1, name: 'a.txt' }]);
    gh.reply('repos/o/r/releases/assets/1', Buffer.from('payload'));
    const out = tempDir(t);
    const result = run(API, ['download', 'o/r', '7', out], { env: gh.env });
    assert.strictEqual(result.status, 0, result.stderr);
    assert.strictEqual(fs.readFileSync(path.join(out, 'a.txt'), 'utf8'), 'payload');

    gh.reply('repos/o/r/releases/7/assets', [{ id: 1, name: '../escape' }]);
    assert.notStrictEqual(run(API, ['download', 'o/r', '7', tempDir(t)], { env: gh.env }).status, 0);
});

// A bare "origin" plus a clone with two commits, so RC tagging runs offline.
function cloneWithTags(t) {
    const dir = tempDir(t);
    const origin = path.join(dir, 'origin.git');
    const work = path.join(dir, 'work');
    const git = (...args) => execFileSync('git', ['-C', work, ...args], { encoding: 'utf8' }).trim();
    execFileSync('git', ['init', '-q', '--bare', origin]);
    execFileSync('git', ['clone', '-q', origin, work], { stdio: 'ignore' });
    const commit = (message) => {
        git('-c', 'user.name=t', '-c', 'user.email=t@example.com', '-c', 'commit.gpgsign=false', 'commit', '-q', '--allow-empty', '-m', message);
        return git('rev-parse', 'HEAD');
    };
    const first = commit('first');
    const second = commit('second');
    git('push', '-q', 'origin', 'HEAD:refs/heads/main');
    const tag = (name, sha) => git('push', '-q', 'origin', `${sha}:refs/tags/${name}`);
    const rc = (...args) => run(RC, args, { cwd: work });
    return { first, second, tag, rc, git };
}

test('next RC number is numeric and ignores malformed tags', (t) => {
    const repo = cloneWithTags(t);
    for (const name of ['v1.1.10-rc.9', 'v1.1.10-rc.10', 'v1.1.10-rc.11.1', 'v1.1.10-rc.x']) {
        repo.tag(name, repo.first);
    }
    assert.strictEqual(repo.rc('next', '1.1.10', repo.second).stdout.trim(), 'v1.1.10-rc.11');
});

test('a rerun for the same commit reuses its RC tag', (t) => {
    const repo = cloneWithTags(t);
    repo.tag('v1.1.10-rc.3', repo.second);
    assert.strictEqual(repo.rc('next', '1.1.10', repo.second).stdout.trim(), 'v1.1.10-rc.3');
});

test('publishing never moves an RC tag that names another commit', (t) => {
    const repo = cloneWithTags(t);
    assert.strictEqual(repo.rc('publish', 'v1.1.10-rc.1', repo.second).status, 0);
    assert.strictEqual(repo.rc('publish', 'v1.1.10-rc.1', repo.second).status, 0);
    assert.notStrictEqual(repo.rc('publish', 'v1.1.10-rc.1', repo.first).status, 0);
    assert.match(repo.git('ls-remote', 'origin', 'refs/tags/v1.1.10-rc.1'), new RegExp(`^${repo.second}`));
});

// The file makensis writes for the Windows build, taken from the installer script itself.
function nsisOutputName() {
    const script = fs.readFileSync(path.join(root, 'build/windows/installer/project.nsi'), 'utf8');
    const outFile = script.match(/^OutFile "(.+)"/m)[1];
    return outFile.split('\\').pop().replace('${INFO_PROJECTNAME}', 'MedMemo').replace('${ARCH}', 'amd64');
}

// Lays out the parts of a Windows build/bin that the release pipeline inspects.
function writeWindowsBuild(dir) {
    const bin = path.join(dir, 'build', 'bin');
    fs.mkdirSync(path.join(bin, 'resources/models/distilbert-ner'), { recursive: true });
    fs.writeFileSync(path.join(bin, 'resources/models/distilbert-ner/model.onnx'), 'model');
    fs.writeFileSync(path.join(bin, 'MedMemo.exe'), 'web/dist/index.html\nweb/dist/assets/index-abc.js\n');
    fs.writeFileSync(path.join(bin, nsisOutputName()), 'installer');
    return bin;
}

test('the Windows installer a build produces is verified and staged for release', (t) => {
    const work = tempDir(t);
    const windows = writeWindowsBuild(work);

    const verified = spawnSync('bash', [path.join(root, 'scripts/build/verify-release-artifact.sh'), 'windows'], {
        cwd: work,
        encoding: 'utf8',
    });
    assert.strictEqual(verified.status, 0, verified.stdout + verified.stderr);

    const others = writeAssets(tempDir(t), RC_TAG);
    const staged = run('scripts/build/prepare-release-assets.sh', [
        RC_TAG, path.join(work, 'release-assets'), others, windows, others, others,
    ]);
    assert.strictEqual(staged.status, 0, staged.stdout + staged.stderr);
});
