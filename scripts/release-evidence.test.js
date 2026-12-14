const test = require('node:test');
const assert = require('node:assert');
const fs = require('fs');
const path = require('path');
const { tempDir, fakeGitHub, run, sha256, writeAssets, installerNames } = require('./testdata/release-fixtures');

const RECORD = 'scripts/build/make-release-evidence.sh';
const VERIFY = 'scripts/build/verify-release-evidence.sh';
const TAG = 'v1.1.10';
const SHA = 'a'.repeat(40);
const TREE = 'b'.repeat(40);
const STEPS = ['install', 'launch', 'upgrade', 'rollback', 'restart'];
const PLATFORMS = {
    'windows-11': ['MedMemoSetup.exe'],
    'fedora-rpm-appimage': [`MedMemo-${TAG}-1.x86_64.rpm`, 'MedMemo-x86_64.AppImage'],
    'debian-deb-container': [`MedMemo_${TAG}_amd64.deb`],
    'macos-intel-quickemu': ['MedMemo_x86_64.dmg'],
    'macos-arm-ci': ['MedMemo_arm64.dmg'],
};

function report(platform, overrides = {}) {
    return {
        platform,
        tester: 'synthetic tester',
        environment: { os: 'TestOS', version: '1', level: 'vm' },
        testedAt: '2026-01-01T00:00:00Z',
        steps: STEPS.map((name) => ({ name, result: 'PASS' })),
        testedAssets: PLATFORMS[platform].map((name) => ({ name, sha256: sha256(`installer ${name}`) })),
        ...overrides,
    };
}

function record(t, body, platform = 'windows-11') {
    const assets = writeAssets(tempDir(t), TAG);
    const out = path.join(tempDir(t), 'evidence.json');
    const env = {
        ...process.env,
        REPORT_JSON: typeof body === 'string' ? body : JSON.stringify(body),
        PLATFORM: platform, TAG, RELEASE_ID: '7', APPROVED_MAIN_SHA: SHA, APPROVED_TREE: TREE,
        RUN_ID: '100', ACTOR: 'maintainer',
    };
    const result = run(RECORD, [assets, out], { env });
    return { ...result, evidence: result.status === 0 ? JSON.parse(fs.readFileSync(out, 'utf8')) : null };
}

test('evidence is derived from the tester report', (t) => {
    const { evidence, stderr } = record(t, report('windows-11'));
    assert.strictEqual(evidence?.result, 'PASS', stderr);
    assert.strictEqual(evidence.tester, 'synthetic tester');
    assert.strictEqual(evidence.approvedTree, TREE);
    assert.strictEqual(evidence.releaseId, '7');
});

test('one failed step records FAIL, never PASS', (t) => {
    const steps = STEPS.map((name) => ({ name, result: name === 'rollback' ? 'FAIL' : 'PASS' }));
    assert.strictEqual(record(t, report('windows-11', { steps })).evidence.result, 'FAIL');
});

const REJECTED = {
    'a report that is not JSON': 'all good',
    'an empty tester': report('windows-11', { tester: ' ' }),
    'a missing test step': report('windows-11', { steps: [{ name: 'install', result: 'PASS' }] }),
    'a digest that differs from the release file': report('windows-11', { testedAssets: [{ name: 'MedMemoSetup.exe', sha256: '0'.repeat(64) }] }),
    'an installer of another platform': report('windows-11', { testedAssets: report('macos-arm-ci').testedAssets }),
    'a report for another platform': report('macos-arm-ci'),
};
for (const [name, body] of Object.entries(REJECTED)) {
    test(`evidence recording rejects ${name}`, (t) => {
        assert.notStrictEqual(record(t, body).status, 0);
    });
}

// A repository state in which every finalize precondition holds.
function releasableRepo(t) {
    const gh = fakeGitHub(t);
    const api = 'repos/o/r';
    const assetDir = writeAssets(tempDir(t), TAG);
    const names = [...installerNames(TAG), 'checksums.txt'];
    const checksumsSha = sha256(fs.readFileSync(path.join(assetDir, 'checksums.txt')));
    names.forEach((name, i) => gh.reply(`${api}/releases/assets/${i + 1}`, fs.readFileSync(path.join(assetDir, name))));
    gh.reply(`${api}/releases/7/assets`, names.map((name, i) => ({ id: i + 1, name })));
    const release = { id: 7, tag_name: TAG, name: `MedMemo ${TAG}`, draft: true, prerelease: false };
    gh.reply(`${api}/releases/7`, release);
    gh.reply(`${api}/releases`, [release]);
    gh.reply(`${api}/git/ref/tags/${TAG}`, { object: { type: 'commit', sha: SHA } });
    gh.reply(`${api}/git/commits/${SHA}`, { tree: { sha: TREE } });
    const runInfo = (workflow, extra) => ({ path: workflow, conclusion: 'success', head_sha: SHA, ...extra });
    gh.reply(`${api}/actions/runs/50`, runInfo('.github/workflows/release.yml', { head_branch: 'v0.0.0-rehearsal.1' }));
    const checks = ['Lint', 'Documentation Check', 'Unit Test', 'Integration Test', 'E2E Test', 'Build',
        'API Docs Drift', 'Windows Config Test', 'Go Vulnerability Check', 'npm Audit Policy', 'Secret Detection'];
    gh.reply(`${api}/commits/${SHA}/check-runs`, { check_runs: checks.map((name) => ({ name, conclusion: 'success' })) });
    gh.reply(`${api}/immutable-releases`, { enabled: true });
    gh.reply(`${api}/issues`, []);

    const evidenceDir = tempDir(t);
    const runIds = Object.keys(PLATFORMS).map((platform, i) => {
        const id = 100 + i;
        gh.reply(`${api}/actions/runs/${id}`, runInfo('.github/workflows/record-release-test.yml', { head_branch: 'main', event: 'workflow_dispatch' }));
        fs.mkdirSync(path.join(evidenceDir, String(id)));
        const evidence = {
            ...report(platform), runId: String(id), releaseId: '7', tag: TAG, approvedMainSha: SHA,
            approvedTree: TREE, checksumsFileSha256: checksumsSha, result: 'PASS',
        };
        fs.writeFileSync(path.join(evidenceDir, String(id), 'evidence.json'), JSON.stringify(evidence));
        return id;
    });
    const notes = path.join(tempDir(t), 'notes.md');
    fs.writeFileSync(notes, 'Windows DEB RPM checksum Known Limitations Not a Medical Device');
    const verify = () => run(VERIFY, [TAG, '7', SHA, '50', checksumsSha, runIds.join(',')], {
        env: { ...gh.env, GITHUB_REPOSITORY: 'o/r', EVIDENCE_DIR: evidenceDir, RELEASE_NOTES_PATH: notes },
    });
    const patchEvidence = (id, change) => {
        const file = path.join(evidenceDir, String(id), 'evidence.json');
        fs.writeFileSync(file, JSON.stringify({ ...JSON.parse(fs.readFileSync(file, 'utf8')), ...change }));
    };
    return { gh, api, verify, patchEvidence };
}

test('finalize verification accepts a complete, consistent release', (t) => {
    const repo = releasableRepo(t);
    // Frozen v2+ stub work is not part of the release and must not block it.
    repo.gh.reply(`${repo.api}/issues`, [{ number: 2, labels: [{ name: 'P1' }, { name: 'frozen' }] }]);
    const result = repo.verify();
    assert.strictEqual(result.status, 0, result.stdout + result.stderr);
    assert.match(result.stdout, /P0-P1-Open: 0/);
});

const BLOCKERS = {
    'immutable releases are disabled': ({ gh, api }) => gh.reply(`${api}/immutable-releases`, { enabled: false }),
    'a P0 issue is open': ({ gh, api }) => gh.reply(`${api}/issues`, [{ number: 1, labels: [{ name: 'P0' }] }]),
    'a required check failed': ({ gh, api }) => gh.reply(`${api}/commits/${SHA}/check-runs`, { check_runs: [{ name: 'Lint', conclusion: 'failure' }] }),
    'a second draft exists for the tag': ({ gh, api }) => gh.reply(`${api}/releases`, [{ id: 7, tag_name: TAG }, { id: 8, tag_name: TAG }]),
    'the tag names another commit': ({ gh, api }) => gh.reply(`${api}/git/ref/tags/${TAG}`, { object: { type: 'commit', sha: 'c'.repeat(40) } }),
    'a platform reported FAIL': ({ patchEvidence }) => patchEvidence(101, { result: 'FAIL' }),
    'evidence was recorded for another tree': ({ patchEvidence }) => patchEvidence(102, { approvedTree: 'c'.repeat(40) }),
    'one platform is covered twice': ({ patchEvidence }) => patchEvidence(103, { platform: 'windows-11' }),
};
for (const [name, breakIt] of Object.entries(BLOCKERS)) {
    test(`finalize verification blocks when ${name}`, (t) => {
        const repo = releasableRepo(t);
        breakIt(repo);
        assert.notStrictEqual(repo.verify().status, 0);
    });
}
