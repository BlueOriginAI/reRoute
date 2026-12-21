import assert from 'node:assert/strict';
import {test} from 'node:test';
import {mkdtemp,writeFile,readFile,rm} from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
import {sourceRepository,repository,payloads,checksumName,stableVersion,checksums,macPayloads,macManifestName,verifyMac} from './release.mjs';
import {createHash} from 'node:crypto';
const root=path.resolve(import.meta.dirname,'..');
test('one stable version with public open-source repo and binaries; old editions are rejected',()=>{
 assert.equal(sourceRepository,'BlueOriginAI/reRoute');
 assert.equal(repository,'BlueOriginAI/reRoute');
 for(const v of ['3.0.0','v3.0.0','12.34.56'])assert.equal(stableVersion(v),v.replace(/^v/,''));
 for(const v of ['v2.10.31-pro.1','2.10.31-pro','v3.0.0-beta.1','01.2.3','v3.0','dev','3.0.0\n','3.0.0;touch /tmp/x'])assert.throws(()=>stableVersion(v));
 assert.equal(new Set(payloads).size,6);
 assert.ok(payloads.includes('reroute-darwin-arm64.dmg'));
 assert.ok(payloads.every(n=>!n.includes('-pro')));
});
test('complete manifest rejects missing/extra assets and detects changed bytes',async t=>{
 const dir=await mkdtemp(path.join(os.tmpdir(),'reroute-release-'));t.after(()=>rm(dir,{recursive:true,force:true}));
 await assert.rejects(checksums(dir));
 for(const name of payloads)await writeFile(path.join(dir,name),`fixture ${name}`);
 await checksums(dir);await checksums(dir,true);
 const text=await readFile(path.join(dir,checksumName),'utf8');assert.equal(text.trim().split('\n').length,6);
 await writeFile(path.join(dir,payloads[0]),'tampered');await assert.rejects(checksums(dir,true),/checksum/);
 await writeFile(path.join(dir,'reroute-pro.zip'),'extra');await assert.rejects(checksums(dir,true),/exactly/);
});
test('development version ignores inherited Pro tags',async t=>{
 const dir=await mkdtemp(path.join(os.tmpdir(),'reroute-version-'));t.after(()=>rm(dir,{recursive:true,force:true}));
 const git=(...args)=>execFileSync('git',args,{cwd:dir,encoding:'utf8',stdio:['ignore','pipe','pipe']});
 git('init','-q');git('config','user.email','fixture@example.invalid');git('config','user.name','Fixture');
 await writeFile(path.join(dir,'fixture'),'source');git('add','.');git('commit','-qm','fixture');git('tag','v2.10.31-pro.1');
 const script=path.join(root,'build/release.mjs');
 const version=()=>execFileSync(process.execPath,[script,'version'],{cwd:dir,encoding:'utf8'}).trim();
 assert.match(version(),/^dev-[a-f0-9]{12}$/);
 git('tag','v3.0.0');assert.equal(version(),'3.0.0');
 await writeFile(path.join(dir,'fixture'),'dirty');assert.match(version(),/^dev-[a-f0-9]{12}-dirty$/);
});
test('release targets require stable version and make rejects unsafe shell values',()=>{
 const make=(args)=>execFileSync('make',args,{cwd:root,encoding:'utf8',stdio:['ignore','pipe','pipe']});
 const commands=make(['-n','release-windows','VERSION=3.0.0']);
 assert.match(commands,/dist\/reroute-windows-/);
 assert.match(commands,/-buildid=reroute-3\.0\.0-[a-f0-9]{40}-(clean|dirty)/);
 assert.throws(()=>make(['check-release-version','VERSION=2.10.31-pro.1']));
 for(const value of ["3.0.0'; false; '",'3.0.0;false','3.0.0`false`','3.0.0"','3.0.0/../../x'])assert.throws(()=>make(['-n','build',`VERSION=${value}`]));
});
test('macOS release targets package only the two desktop DMGs',()=>{
 const targets=process.platform==='darwin'?['release-macos','release']:['release-macos'];
 for(const target of targets){
  const commands=execFileSync('make',['-n',target,'VERSION=3.0.0'],{cwd:root,encoding:'utf8'});
  assert.match(commands,/for arch in arm64 amd64/);
  assert.match(commands,/bash build\/package-macos\.sh/);
  assert.doesNotMatch(commands,/release-cli|reroute-cli-/);
 }
});
test('release tag must belong to Go main and have one stable tag per commit',async t=>{
 const dir=await mkdtemp(path.join(os.tmpdir(),'reroute-tag-'));t.after(()=>rm(dir,{recursive:true,force:true}));
 const git=(...args)=>execFileSync('git',args,{cwd:dir,encoding:'utf8',stdio:['ignore','pipe','pipe']});
 git('init','-q');git('config','user.email','fixture@example.invalid');git('config','user.name','Fixture');
 await writeFile(path.join(dir,'fixture'),'old');git('add','.');git('commit','-qm','old');git('tag','v2.0.0');git('update-ref','refs/remotes/origin/main','HEAD');
 const validate=tag=>execFileSync(process.execPath,[path.join(root,'build/release.mjs'),'validate-tag',tag],{cwd:dir,encoding:'utf8',stdio:['ignore','pipe','pipe']});
 assert.throws(()=>validate('v2.0.0'));
 await writeFile(path.join(dir,'go.mod'),'module github.com/remocode/reroute\n');git('add','.');git('commit','-qm','go');git('tag','v3.0.0');
 assert.throws(()=>validate('v3.0.0'));
 git('update-ref','refs/remotes/origin/main','HEAD');assert.equal(JSON.parse(validate('v3.0.0')).version,'3.0.0');
 git('tag','v3.0.1');assert.throws(()=>validate('v3.0.0'));
});

test('macOS packaging uses local profiles and refuses GitHub Actions',async t=>{
 const dir=await mkdtemp(path.join(os.tmpdir(),'reroute-macos-auth-'));t.after(()=>rm(dir,{recursive:true,force:true}));
 const stub=`#!/bin/bash
case "\${0##*/}" in
 uname) printf 'Darwin\\n';;
 security) printf '%s\\n' "\${MOCK_IDENTITIES}";;
 node) printf '3.0.0\\n';;
 go) printf 'arm64\\n';;
 make|codesign|ditto) :;;
 xcrun) printf '%s\\n' "$@" > "$AUTH_LOG"; exit 42;;
esac
`;
 for(const command of ['uname','security','node','go','make','codesign','ditto','xcrun'])await writeFile(path.join(dir,command),stub,{mode:0o700});
 const log=path.join(dir,'auth.log');
 const base={...process.env,PATH:`${dir}:${process.env.PATH}`,VERSION:'3.0.0',AUTH_LOG:log,MOCK_IDENTITIES:'1) 012345 "Developer ID Application: Fixture (TEAM)"'};
 for(const name of ['GITHUB_ACTIONS','MACOS_SIGN_IDENTITY','APPLE_NOTARY_PROFILE','APPLE_ID','APPLE_APP_PASSWORD','APPLE_TEAM_ID'])delete base[name];
 const run=async extra=>{
  await rm(log,{force:true});
  let error;
  try{execFileSync('/bin/bash',[path.join(root,'build/package-macos.sh')],{cwd:dir,env:{...base,...extra},stdio:['ignore','pipe','pipe']});}catch(e){error=e;}
  return {status:error?.status,message:error?.stderr?.toString(),args:await readFile(log,'utf8').catch(()=>null)};
 };
 let result=await run({});assert.equal(result.status,42);assert.match(result.args,/--keychain-profile\nremocode-notary\n/);assert.match(result.args,/--no-s3-acceleration\n/);
 result=await run({APPLE_NOTARY_PROFILE:'custom-profile'});assert.equal(result.status,42);assert.match(result.args,/custom-profile/);
 result=await run({GITHUB_ACTIONS:'true'});assert.equal(result.status,1);assert.match(result.message,/must be built locally/);assert.equal(result.args,null);
 result=await run({MOCK_IDENTITIES:base.MOCK_IDENTITIES+'\n2) 987654 "Developer ID Application: Other (OTHER)"'});assert.equal(result.status,1);assert.match(result.message,/Set MACOS_SIGN_IDENTITY/);assert.equal(result.args,null);
});

test('local Mac assets reject a different commit, version or content',async t=>{
 const dir=await mkdtemp(path.join(os.tmpdir(),'reroute-mac-manifest-'));t.after(()=>rm(dir,{recursive:true,force:true}));
 const sha='a'.repeat(40),version='3.0.0',files={};
 for(const name of macPayloads){const bytes=Buffer.from(`fixture ${name}`);await writeFile(path.join(dir,name),bytes);files[name]=createHash('sha256').update(bytes).digest('hex');}
 assert.equal(macPayloads.length,2);
 await writeFile(path.join(dir,macManifestName),JSON.stringify({sha,version,files}));
 await verifyMac(dir,sha,version);
 await assert.rejects(verifyMac(dir,'b'.repeat(40),version),/release commit/);
 await assert.rejects(verifyMac(dir,sha,'3.0.1'),/release commit/);
 await writeFile(path.join(dir,macPayloads[0]),'tampered');await assert.rejects(verifyMac(dir,sha,version),/hashes/);
 await rm(path.join(dir,macPayloads[0]));await assert.rejects(verifyMac(dir,sha,version));
});

test('release workflow combines local Mac assets and publishes only a complete verified draft',async()=>{
 const workflow=await readFile(path.join(root,'.github/workflows/release.yml'),'utf8');
 assert.doesNotMatch(workflow,/repository-dispatch|remocode\/reroute-releases/);
 assert.match(workflow,/GH_TOKEN: \$\{\{ github.token \}\}/);
 assert.match(workflow,/GH_SOURCE_TOKEN: \$\{\{ github.token \}\}/);
 assert.doesNotMatch(workflow,/--repo BlueOriginAI\/reRoute-source\s/);
 assert.match(workflow,/workflow_dispatch:/);assert.doesNotMatch(workflow,/^  push:/m);
 for(const s of ['release.mjs publish','environment: release','release.mjs require-green','release.mjs verify-mac','ubuntu-24.04-arm'])assert.ok(workflow.includes(s),s);
 assert.doesNotMatch(workflow,/macos-15|MACOS_CERTIFICATE|APPLE_APP_PASSWORD|release-macos|security import/);
 assert.doesNotMatch(workflow,/release-cli|reroute-cli-|android\/arm64/);
 const script=await readFile(path.join(root,'build/package-macos.sh'),'utf8');
 for(const s of ['codesign --verify','notarytool submit','stapler staple','--keepParent reRoute.app','grep -qx Accepted'])assert.ok(script.includes(s),s);
});
