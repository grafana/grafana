import { generateLlmsFiles } from './generate';

async function main(): Promise<void> {
  const buildDir = process.argv[2];
  if (!buildDir) {
    throw new Error('Pass the Storybook build folder as the first argument.');
  }

  const baseUrl = process.env.STORYBOOK_LLMS_BASE_URL || undefined;
  const { componentPages, guidePages } = await generateLlmsFiles({ buildDir, baseUrl });

  console.log(
    `Wrote llms.txt, llms-full.txt and ${componentPages + guidePages} pages (${componentPages} components, ${guidePages} guides) to ${buildDir}`
  );
}

main().catch((error: unknown) => {
  console.error(error instanceof Error ? error.message : error);
  process.exitCode = 1;
});
