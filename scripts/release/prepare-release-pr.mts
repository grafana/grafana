// Prepares the next release: checks that the last release of every independent package is tagged, then asks
// Nx to bump the versions from the conventional commits since those tags and to write the changelog entries.
// Both steps change files in the working tree, and the next step commits them to the version PR branch.
//
// Usage: node scripts/release/prepare-release-pr.mts <output-file> <versions-file>
// Needs the git tags fetched. Run from the repo root. Writes changed=true to the output file when Nx wrote the
// version and the changelog, and changed=false when there was nothing to write, so the next step runs only when
// there are changes. The versions file lists the new version of each package as markdown, for the pull request body.

import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';
import { releaseChangelog, releaseVersion } from 'nx/release';

import { getIndependentPackages, tagFor, type IndependentPackage } from './lib/independent-packages.mts';

// Nx counts commits from the tag of the last release. Without it, it would version from commits that were
// already released, so the first package whose tag is missing is reported.
export function findMissingTag(
  packages: IndependentPackage[],
  versions: Record<string, string>,
  existingTags: string[]
): { name: string; version: string; tag: string } | undefined {
  for (const pkg of packages) {
    const version = versions[pkg.manifestPath];
    const tag = tagFor(pkg.name, version);
    if (!existingTags.includes(tag)) {
      return { name: pkg.name, version, tag };
    }
  }
  return undefined;
}

// Nx also returns projects that depend on the packages, which are not released here, so only the packages count.
export function hasNewVersion(
  packages: IndependentPackage[],
  projectsVersionData: Record<string, { newVersion: string | null }>
): boolean {
  return packages.some((pkg) => projectsVersionData[pkg.name]?.newVersion);
}

export function formatNewVersions(
  packages: IndependentPackage[],
  projectsVersionData: Record<string, { currentVersion: string; newVersion: string | null }>
): string {
  const lines = packages.flatMap((pkg) => {
    const data = projectsVersionData[pkg.name];
    if (!data?.newVersion) {
      return [];
    }
    return [`- \`${pkg.name}\`: ${data.currentVersion} → ${data.newVersion}`];
  });
  return `${lines.join('\n')}\n`;
}

function tagExists(tag: string): boolean {
  try {
    execFileSync('git', ['rev-parse', '-q', '--verify', `refs/tags/${tag}`], { stdio: 'ignore' });
    return true;
  } catch {
    return false;
  }
}

if (import.meta.main) {
  try {
    const outputPath = process.argv[2];
    if (!outputPath) {
      throw new Error('Pass the path of the file to write the step outputs to.');
    }
    const versionsPath = process.argv[3];
    if (!versionsPath) {
      throw new Error('Pass the path of the file to write the new versions to.');
    }

    const packages = await getIndependentPackages();

    // Without packages the project list would be empty, which Nx may read as "every project".
    if (packages.length === 0) {
      console.error('::notice::There are no independent packages to release.');
      writeFileSync(outputPath, JSON.stringify({ changed: false }));
      process.exit(0);
    }

    const versions = Object.fromEntries(
      packages.map(({ manifestPath }) => [manifestPath, JSON.parse(readFileSync(manifestPath, 'utf8')).version])
    );
    const existingTags = packages
      .map((pkg) => tagFor(pkg.name, versions[pkg.manifestPath]))
      .filter((tag) => tagExists(tag));

    const missing = findMissingTag(packages, versions, existingTags);
    if (missing) {
      console.error(
        `::error::The tag ${missing.tag} does not exist, so Nx cannot tell which commits are new. Create it on the commit that published ${missing.name} ${missing.version}, for example by running the "Create Release Tag" workflow from the Actions tab with that tag and commit, then run this workflow again.`
      );
      process.exit(1);
    }

    const options = {
      projects: packages.map((pkg) => pkg.name),
      gitCommit: false,
      gitTag: false,
      stageChanges: false,
    };

    const versionResult = await releaseVersion(options);
    if (!hasNewVersion(packages, versionResult.projectsVersionData)) {
      console.error('::notice::No package has releasable commits since its last release.');
      writeFileSync(outputPath, JSON.stringify({ changed: false }));
      process.exit(0);
    }

    await releaseChangelog({
      ...options,
      versionData: versionResult.projectsVersionData,
      releaseGraph: versionResult.releaseGraph,
    });
    writeFileSync(versionsPath, formatNewVersions(packages, versionResult.projectsVersionData));
    writeFileSync(outputPath, JSON.stringify({ changed: true }));
  } catch (error) {
    console.error(`::error::${error instanceof Error ? error.message : String(error)}`);
    process.exit(1);
  }
}
