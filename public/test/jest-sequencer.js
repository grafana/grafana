const DefaultSequencer = require('@jest/test-sequencer').default;
const fs = require('fs');
const path = require('path');

/**
 * Splits test files across CI shards by their recorded duration instead of by a hash of their
 * path, so every shard finishes at about the same time.
 *
 * JEST_SHARD_DURATIONS points at a JSON object of `{ "<path relative to rootDir>": seconds }`,
 * written by public/test/jest-durations-reporter.js. Every shard must read the same file: each one
 * computes the whole assignment and keeps its own part, so different inputs would drop or repeat
 * tests. Without the variable, Jest's default sharding is used.
 */
class DurationShardSequencer extends DefaultSequencer {
  shard(tests, options) {
    const file = process.env.JEST_SHARD_DURATIONS;
    if (!file) {
      return super.shard(tests, options);
    }

    const durations = JSON.parse(fs.readFileSync(file, 'utf8'));
    const known = Object.values(durations).sort((a, b) => a - b);
    // Files that have no recorded duration yet (new tests) count as a typical file.
    const fallback = known.length ? known[Math.floor(known.length / 2)] : 1;

    const items = tests
      .map((test) => {
        const relativePath = path.relative(test.context.config.rootDir, test.path).split(path.sep).join('/');
        return { test, relativePath, duration: durations[relativePath] ?? fallback };
      })
      // Longest first, then by path, so that every shard computes the same assignment.
      .sort((a, b) => b.duration - a.duration || (a.relativePath < b.relativePath ? -1 : 1));

    // Longest-processing-time-first: each file goes to the shard with the least work so far.
    const loads = new Array(options.shardCount).fill(0);
    const shardTests = [];
    for (const item of items) {
      let target = 0;
      for (let i = 1; i < loads.length; i++) {
        if (loads[i] < loads[target]) {
          target = i;
        }
      }
      loads[target] += item.duration;
      if (target === options.shardIndex - 1) {
        shardTests.push(item.test);
      }
    }
    return shardTests;
  }
}

module.exports = DurationShardSequencer;
