const test = require('node:test');
const assert = require('node:assert');
const fs = require('fs');
const path = require('path');
const { tempDir, fakeGitHub, run } = require('./testdata/release-fixtures');

const BODY = 'scripts/build/render-release-body.sh';
const CLEANUP = 'scripts/cleanup-releases.sh';

test('release body puts user notes first, pins links to the tag, then lists proof', () => {
    const result = run(BODY, ['o/r', 'v1.1.10'], { input: 'Approved-Main-SHA: abc\n' });
    assert.strictEqual(result.status, 0, result.stderr);
    const body = result.stdout;
    const notes = fs.readFileSync(path.join(__dirname, '..', 'docs/release-notes/v1.1.10.md'), 'utf8');
    assert.ok(body.startsWith(notes.split('\n')[0]));
    for (const file of ['docs/release-notes/v1.1.10.md', 'docs/i18n/zh-Hans-CN/release-notes/v1.1.10.md']) {
        assert.ok(body.includes(`https://github.com/o/r/blob/v1.1.10/${file}`), file);
    }
    assert.ok(body.indexOf('Approved-Main-SHA: abc') > body.indexOf('### Release process evidence'));
    assert.doesNotMatch(body, /blob\/main/);
    // Relative links break on the release page.
    assert.doesNotMatch(body, /\]\(\.\.?\//);
    const manifest = require('./build/release-assets-manifest.json');
    for (const asset of manifest.assets) {
        assert.ok(body.includes(asset.name.replace('${VERSION}', 'v1.1.10')), asset.name);
    }
});

test('a rehearsal body uses the notes of the product version', () => {
    const result = run(BODY, ['o/r', 'v0.0.0-rehearsal.1'], { input: '' });
    assert.ok(result.stdout.includes('/blob/v0.0.0-rehearsal.1/docs/release-notes/v1.1.10.md'), result.stderr);
});

function inventory(t, releases) {
    const gh = fakeGitHub(t);
    gh.reply('repos/o/r/releases', releases);
    const result = run(CLEANUP, ['o/r'], { env: gh.env });
    return { ...result, calls: result.status === 0 ? gh.calls() : '' };
}

const release = (id, tag, extra = {}) => ({
    id, tag_name: tag, draft: false, prerelease: false, created_at: `2026-01-0${id}T00:00:00Z`, assets: [], ...extra,
});

test('release inventory lists every ID, keeps unknown versions and never writes', (t) => {
    const { stdout, stderr, calls } = inventory(t, [
        release(1, 'v9.9.9'),
        release(2, 'v1.1.7', { draft: true, assets: [{ name: 'MedMemoSetup.exe' }] }),
        release(3, 'v1.1.7', { draft: true, assets: [{ name: 'MedMemo_arm64.dmg' }] }),
    ]);
    for (const id of ['1', '2', '3']) {
        assert.match(stdout, new RegExp(`^${id}\\t`, 'm'), stderr);
    }
    assert.match(stdout, /^2\t.*MedMemoSetup\.exe.*keep: review duplicate tag/m);
    assert.match(stdout, /^1\t.*\tkeep/m);
    assert.doesNotMatch(calls, /DELETE|PATCH|POST|--method/);
});

test('release inventory has no delete mode', (t) => {
    const gh = fakeGitHub(t);
    gh.reply('repos/o/r/releases', [release(1, 'v1.0.0')]);
    assert.notStrictEqual(run(CLEANUP, ['--execute'], { env: gh.env }).status, 0);
});

test('release inventory stops when the listing is incomplete', (t) => {
    assert.notStrictEqual(run(CLEANUP, ['o/r'], { env: fakeGitHub(t).env }).status, 0);
});
