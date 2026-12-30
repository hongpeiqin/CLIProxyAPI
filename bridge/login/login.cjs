/*
 * A single disposable Muse sign-in window on a virtual display. Only the
 * stdio channel of its launcher can request a handoff; no debugging socket.
 */
'use strict';
const {spawn,execFileSync} = require('node:child_process');
const {createInterface} = require('node:readline');
const {chromium} = require('/opt/muse/playwright-core');
const fs = require('node:fs');
const net = require('node:net');
const sleep = ms => new Promise(resolve=>setTimeout(resolve,ms));
const end = () => process.exit(0);
process.on('uncaughtException', end);
process.on('unhandledRejection', end);
process.on('SIGTERM', end);
setTimeout(end, 20*60*1000).unref();
process.env.DISPLAY=':81';
process.env.HOME='/home/browser';
process.env.XDG_RUNTIME_DIR='/tmp/runtime';
fs.mkdirSync('/tmp/runtime',{mode:0o700});
const start = (exe, args) => {
  const child=spawn(exe,args,{stdio:'ignore'});
  child.on('error',end);
  child.on('exit',end);
  return child;
};
async function waitPort(port) {
  for(let i=0;i<80;i++) {
    if(await new Promise(resolve=>{
      const socket=net.connect({host:'127.0.0.1',port});
      socket.on('connect',()=>{socket.destroy();resolve(true)});
      socket.on('error',()=>resolve(false));
    })) return;
    await sleep(100);
  }
  throw Error();
}
const respond = msg=>process.stdout.write(JSON.stringify(msg)+'\n');
async function main() {
  start('/usr/bin/Xvfb',[':81','-screen','0','1100x750x24','-nolisten','tcp','-noreset']);
  for(let i=0;i<60;i++) {
    try {execFileSync('/usr/bin/xdpyinfo',[],{stdio:'ignore'});break}
    catch {await sleep(100)}
  }
  start('/usr/bin/openbox',['--sm-disable']);
  start('/usr/bin/x11vnc',['-display',':81','-localhost','-rfbport','5900','-forever',
    '-noxdamage','-seldir','recv','-nopw','-quiet','-repeat','-shared']);
  await waitPort(5900);
  start('/usr/bin/websockify',['127.0.0.1:6080','127.0.0.1:5900']);
  await waitPort(6080);
  const browser=await chromium.launch({
    executablePath:'/usr/lib/chromium/chromium',headless:false,timeout:28000,
    args:['--no-first-run','--no-default-browser-check','--disable-sync','--disable-dev-shm-usage',
          '--disable-gpu','--disable-extensions','--window-position=0,0','--window-size=1100,750','--start-maximized','--lang=zh-CN']
  });
  browser.on('disconnected',end);
  const ctx=await browser.newContext({viewport:null,acceptDownloads:false,locale:'zh-CN'});
  const page=await ctx.newPage();
  ctx.on('page',p=>p.on('close',()=>{if(!ctx.pages().length) end()}));
  page.on('close',()=>{if(!ctx.pages().length) end()});
  const target='https://muse.ai/';
  function visit(){ page.goto(target,{waitUntil:'domcontentloaded',timeout:45000}).catch(()=>{}) }
  visit();
  respond({ready:true});
  const input=createInterface({input:process.stdin,terminal:false});
  input.on('close',end);
  for await (const cmd of input) {
    if(cmd==='close') return end();
    if(cmd==='home'){visit();respond({ok:true});continue}
    if(cmd!=='confirm'){respond({ok:false});continue}
    // Bound to a new nonpersistent context created above. No external profiles,
    // file imports, arbitrary domains or client-selected destinations.
    const onMuse=ctx.pages().some(p=>{
      try {return new URL(p.url()).origin==='https://muse.ai'} catch{return false}
    });
    if(!onMuse){respond({ok:false});continue}
    const allowed=new Set(['hatch_sess','hatch_vml','__Host-hatch_one_tap','hatch_native_auth_device']);
    const cookies={},expires={};
    for(const c of await ctx.cookies(target+'api/session')){
      if(!allowed.has(c.name)||!c.value||cookies[c.name])continue;
      cookies[c.name]=c.value;
      if(c.expires>0)expires[c.name]=Math.floor(c.expires);
    }
    if(!cookies.hatch_sess){respond({ok:false});continue}
    respond({ok:true,cookies,expires});
  }
}
main().catch(end);
