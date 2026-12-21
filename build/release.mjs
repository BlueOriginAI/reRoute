#!/usr/bin/env node
import { createHash } from 'node:crypto';
import { readFile, writeFile, readdir, stat } from 'node:fs/promises';
import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export const sourceRepository = 'BlueOriginAI/reRoute';
export const repository = 'BlueOriginAI/reRoute';
export const payloads = [
  'reroute-darwin-amd64.dmg', 'reroute-darwin-arm64.dmg',
  'reroute-linux-amd64', 'reroute-linux-arm64',
  'reroute-windows-amd64.exe', 'reroute-windows-arm64.exe',
].sort();
export const checksumName = 'SHA256SUMS.txt';
export const macPayloads = payloads.filter(name => name.includes('darwin-'));
export const macManifestName = 'macos-build.json';
async function macManifest(dir, sha, version) {
  const files = {};
  for (const name of macPayloads) {
    const file = path.join(dir,name);
    if (!(await stat(file)).isFile() || !(await stat(file)).size) throw new Error(`Missing local Mac asset: ${name}`);
    files[name] = createHash('sha256').update(await readFile(file)).digest('hex');
  }
  return {sha,version,files};
}
export async function verifyMac(dir, sha, version) {
  const expected = await macManifest(dir,sha,stableVersion(version));
  const actual = JSON.parse(await readFile(path.join(dir,macManifestName),'utf8'));
  if (JSON.stringify(actual) !== JSON.stringify(expected)) throw new Error('Local Mac assets must match the release commit, version and hashes');
}
async function uploadMac(tag, dir) {
  if (process.platform !== 'darwin' || process.env.GITHUB_ACTIONS === 'true') throw new Error('Mac assets must be prepared on a local Mac');
  const version = stableVersion(tag);
  if (tag !== `v${version}`) throw new Error('Draft version must have a v prefix');
  const sha = git('rev-parse','HEAD');
  if (git('status','--porcelain')) throw new Error('Build and upload from a clean checkout');
  execFileSync('git',['merge-base','--is-ancestor',sha,'origin/main']);
  execFileSync('bash',['build/verify-macos.sh',dir,version,sha],{stdio:'inherit'});
  await writeFile(path.join(dir,macManifestName),JSON.stringify(await macManifest(dir,sha,version))+'\n');
  const existing = execFileSync('gh',['api',`repos/${repository}/releases?per_page=100`],{encoding:'utf8'});
  const release = JSON.parse(existing).find(r=>r.tag_name===tag);
  if (release && (!release.draft || release.prerelease)) throw new Error('Only a draft can receive local Mac assets');
  if (release) {
    const previous = JSON.parse(execFileSync('gh',['release','download',tag,'--repo',repository,'--pattern',macManifestName,'--output','-'],{encoding:'utf8'}));
    if (previous.sha !== sha) throw new Error('Existing Mac draft belongs to a different source commit');
  }
  if (!release) execFileSync('gh',['release','create',tag,'--repo',repository,'--draft','--title',`reRoute ${tag}`,'--notes',`Source: ${sourceRepository}@${sha}. Local Mac candidate; verification pending.`],{stdio:'inherit'});
  execFileSync('gh',['release','upload',tag,...[...macPayloads,macManifestName].map(n=>path.join(dir,n)),'--repo',repository,'--clobber'],{stdio:'inherit'});
}
export function stableVersion(value) {
  if (!/^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(value || '')) throw new Error('Release version must be X.Y.Z or vX.Y.Z; edition and prerelease suffixes are not supported.');
  return value.replace(/^v/, '');
}
const git = (...args) => execFileSync('git', args, {encoding:'utf8'}).trim();
export function localVersion() {
  try {
    const tags = git('tag','--points-at','HEAD').split('\n').filter(tag => /^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(tag));
    if (tags.length > 1) return `dev-${git('rev-parse','--short=12','HEAD')}`;
    const dirty = git('status','--porcelain').length > 0;
    if (tags.length === 1 && !dirty) return stableVersion(tags[0]);
    return `dev-${git('rev-parse','--short=12','HEAD')}${dirty ? '-dirty' : ''}`;
  } catch { return 'dev'; }
}
export async function checksums(dir, verify = false) {
  const names = (await readdir(dir)).sort();
  const expected = [...payloads, ...(verify ? [checksumName] : [])].sort();
  if (JSON.stringify(names) !== JSON.stringify(expected)) throw new Error(`Release assets must be exactly: ${expected.join(', ')}`);
  const rows = [];
  for (const name of payloads) {
    const file = path.join(dir,name);
    if (!(await stat(file)).isFile() || !(await stat(file)).size) throw new Error(`Empty or invalid release asset: ${name}`);
    rows.push(`${createHash('sha256').update(await readFile(file)).digest('hex')}  ${name}`);
  }
  const text = rows.join('\n') + '\n';
  if (verify) {
    if (await readFile(path.join(dir,checksumName),'utf8') !== text) throw new Error('Release checksum manifest does not match assets');
  } else await writeFile(path.join(dir,checksumName),text);
}
export function validateTag(tag) {
  const version = stableVersion(tag);
  if (tag !== `v${version}`) throw new Error('Release tag must have a v prefix');
  const sha = git('rev-parse',`${tag}^{commit}`);
  if (git('show',`${sha}:go.mod`).split('\n')[0] !== 'module github.com/remocode/reroute') throw new Error('Release tag must point to the Go implementation');
  execFileSync('git',['merge-base','--is-ancestor',sha,'origin/main']);
  if (git('tag','--points-at',sha).split('\n').filter(t => /^v\d+\.\d+\.\d+$/.test(t)).length !== 1) throw new Error('A commit must have exactly one stable release tag');
  return {version,sha};
}
function github(...args) { return JSON.parse(execFileSync('gh',args,{encoding:'utf8'})); }
export function requireGreen(sha) {
  const runs = JSON.parse(execFileSync('gh',['run','list','--repo',sourceRepository,'--workflow','test.yml','--commit',sha,'--event','push','--limit','100','--json','headSha,conclusion,status'],{encoding:'utf8',env:{...process.env,GH_TOKEN:process.env.GH_SOURCE_TOKEN || process.env.GH_TOKEN}}));
  const latest = runs.find(run => run.headSha === sha);
  if (!latest || latest.status !== 'completed' || latest.conclusion !== 'success') throw new Error('A successful completed Test push run at this exact commit is required');
}
export async function publish(tag, dir) {
  const {version,sha} = validateTag(tag);
  requireGreen(sha);
  await checksums(dir,true);
  const release = github('release','view',tag,'--repo',repository,'--json','isDraft,isPrerelease,assets');
  if (!release.isDraft || release.isPrerelease) throw new Error('Only a verified stable draft may be published');
  if (JSON.stringify(release.assets.map(a=>a.name).sort()) !== JSON.stringify([...payloads,checksumName].sort())) throw new Error('Draft release has incomplete or unexpected assets');
  // Publishing must not move Latest backwards when versions are released out of order.
  const releases = github('api',`repos/${repository}/releases?per_page=100`);
  const numbers = v => stableVersion(v).split('.').map(BigInt);
  const newer = (a,b) => {const x=numbers(a),y=numbers(b);for(let i=0;i<3;i++){if(x[i]!==y[i])return x[i]>y[i];}return false;};
  const latest = !releases.some(r=>!r.draft&&!r.prerelease&&/^v\d+\.\d+\.\d+$/.test(r.tag_name)&&newer(r.tag_name,version));
  execFileSync('gh',['release','edit',tag,'--repo',repository,'--draft=false',`--latest=${latest}`],{stdio:'inherit'});
}
async function main() {
  const [action,value,dir] = process.argv.slice(2);
  if (action === 'version') console.log(localVersion());
  else if (action === 'validate-version') console.log(stableVersion(value));
  else if (action === 'manifest') console.log([...payloads,checksumName].join('\n'));
  else if (action === 'upload-mac') await uploadMac(value,dir || 'dist');
  else if (action === 'verify-mac') await verifyMac(value,dir,process.argv[5]);
  else if (action === 'checksums') await checksums(value);
  else if (action === 'verify') await checksums(value,true);
  else if (action === 'validate-tag') console.log(JSON.stringify(validateTag(value)));
  else if (action === 'require-green') requireGreen(value);
  else if (action === 'publish') await publish(value,dir);
  else throw new Error('Usage: release.mjs version|validate-version VERSION|manifest|checksums DIR|verify DIR|validate-tag TAG|require-green SHA|upload-mac TAG DIR|verify-mac DIR SHA VERSION|publish TAG DIR');
}
if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) main().catch(error=>{console.error(error.message);process.exitCode=1;});
