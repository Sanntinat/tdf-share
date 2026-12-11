// Prints a Markdown summary of a Newman JUnit report, for the GitHub job
// summary: node postman/summary.js postman/results/junit.xml
const fs = require('node:fs');

const xml = fs.readFileSync(process.argv[2], 'utf8');
let tests = 0;
let failed = 0;
const failing = [];
for (const [, attrs] of xml.matchAll(/<testsuite (.*?)>/g)) {
  const get = (name) => Number((attrs.match(new RegExp(`\\b${name}="(\\d+)"`)) || [])[1] || 0);
  const name = (attrs.match(/\bname="([^"]*)"/) || [])[1];
  const bad = get('failures') + get('errors');
  tests += get('tests');
  failed += bad;
  if (bad > 0) failing.push(`- ${name}: ${bad} failed`);
}
console.log('### Postman collection\n');
console.log(`${tests - failed} of ${tests} assertions passed.`);
if (failing.length) console.log(`\n${failing.join('\n')}`);
