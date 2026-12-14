const test = require('node:test');
const assert = require('node:assert');
const { classifyLicense } = require('./licenses/generate-go-licenses');

// Real license files usually omit the license title, so detection must rest on
// the grant wording; anything unrecognized has to stay UNKNOWN.
const CASES = [
    ['BSD-3-Clause', 'Redistribution and use in source and binary forms, with or\nwithout modification... Neither the name of Google LLC nor'],
    ['BSD-2-Clause', 'Redistribution and use in source and binary forms, with or without modification, are permitted'],
    ['MIT', 'Permission is hereby granted, free of charge, to any person obtaining a copy'],
    ['ISC', 'Permission to use, copy, modify, and/or distribute this software for any purpose'],
    ['Apache-2.0', 'Apache License\n   Version 2.0, January 2004'],
    ['MPL-2.0', 'Mozilla Public License Version 2.0 ... GNU General Public License'],
    ['CC-BY-4.0', 'Creative Commons Attribution 4.0 International Public License'],
    ['GPL', 'GNU GENERAL PUBLIC LICENSE\n Version 3, 29 June 2007'],
    ['FTL OR GPL', 'subject to your choice of exactly one: the FreeType License or the GNU General Public License'],
    ['UNKNOWN', 'All rights reserved.'],
];

for (const [expected, text] of CASES) {
    test(`classifies ${expected}`, () => {
        assert.strictEqual(classifyLicense(text), expected);
    });
}

test('the Chinese list links back to files from its own directory', () => {
    const { toChinese } = require('./licenses/merge-licenses');
    const zh = toChinese('> 🌐 [中文版本](./docs/i18n/zh-Hans-CN/THIRD_PARTY_LICENSES.md)\n[MIT License](./LICENSE)\n');
    assert.strictEqual(zh, '> 🌐 [English version](../../../THIRD_PARTY_LICENSES.md)\n[MIT License](../../../LICENSE)\n');
});
