const fs = require('fs');
const path = require('path');

/**
 * Records how long each test file took, as `{ "<path relative to rootDir>": seconds }`, for
 * public/test/jest-sequencer.js to balance CI shards with. Writes to JEST_DURATIONS_OUTPUT, so it
 * can be added with `--reporters` (which cannot pass reporter options).
 */
class DurationsReporter {
  constructor(globalConfig) {
    this.rootDir = globalConfig.rootDir;
    this.outputFile = process.env.JEST_DURATIONS_OUTPUT || 'reports/jest-durations.json';
    this.durations = {};
  }

  onTestResult(_test, result) {
    const relativePath = path.relative(this.rootDir, result.testFilePath).split(path.sep).join('/');
    this.durations[relativePath] = Math.round(result.perfStats.end - result.perfStats.start) / 1000;
  }

  onRunComplete() {
    fs.mkdirSync(path.dirname(this.outputFile), { recursive: true });
    fs.writeFileSync(this.outputFile, JSON.stringify(this.durations, null, 2) + '\n');
  }
}

module.exports = DurationsReporter;
