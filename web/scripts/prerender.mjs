import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, '..');
const distDir = path.join(rootDir, 'dist');
const ssrDir = path.join(rootDir, 'dist-ssr');
const indexPath = path.join(distDir, 'index.html');
const ssrEntryPath = path.join(ssrDir, 'entry-server.js');

const PLACEHOLDER = '<!--PRERENDER_HTML-->';

const template = fs.readFileSync(indexPath, 'utf-8');
if (!template.includes(PLACEHOLDER)) {
  throw new Error(`Expected ${PLACEHOLDER} placeholder in ${indexPath}`);
}

const { renderMarketingPage } = await import(pathToFileURL(ssrEntryPath).href);
const renderedHtml = renderMarketingPage();

const requiredMarkers = [
  'id="about"',
  'id="architecture"',
  'id="domains"',
  'id="self-host"',
  'id="pricing"',
  'Your memory graph.',
  'Free (Local)',
  'Pro 5×',
];

for (const marker of requiredMarkers) {
  if (!renderedHtml.includes(marker)) {
    throw new Error(`Prerendered HTML missing expected SEO marker: ${marker}`);
  }
}

const finalHtml = template.replace(PLACEHOLDER, renderedHtml);
fs.writeFileSync(indexPath, finalHtml, 'utf-8');
fs.writeFileSync(path.join(distDir, '.keep'), '', 'utf-8');

// Remove temporary SSR bundle so Go //go:embed only packages clean client dist assets.
fs.rmSync(ssrDir, { recursive: true, force: true });

console.log(
  `[prerender] Injected ${renderedHtml.length.toLocaleString('en-US')} bytes of static SEO HTML into dist/index.html`,
);
