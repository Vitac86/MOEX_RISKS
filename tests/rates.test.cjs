// The dashboard must request the early archive only for full-history research.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const app = fs.readFileSync(path.join(__dirname,'..','frontend','app.js'),'utf8');

test('choose the correct ISS source, keep the date filter, and avoid repeated requests',async()=>{
  const requests=[];
  const sandbox={
    window:{addEventListener(){}}, localStorage:{getItem(){return null}},
    setTimeout(fn){return fn()}, clearTimeout(){}, setInterval(){}, clearInterval(){},
    capture:{Sync:async(...args)=>requests.push(args), Status:async()=>({Until:'2025-04-04'})}
  };
  vm.createContext(sandbox);
  vm.runInContext(app,sandbox);
  vm.runInContext(`
    api=capture;statusInfo={Until:'2025-04-04'};
    notice=queue=refreshSources=refreshBookAfterSync=()=>{};
    cfg.from='2025-03-28';cfg.to='2025-04-03';
  `,sandbox);
  for(const mode of ['FIX','H','FULL','FULL','H']){
    vm.runInContext("cfg.level='"+mode+"';scheduleRates()",sandbox);
    await new Promise(resolve=>setImmediate(resolve));
  }
  assert.deepEqual(requests,['rates','fullRates','rates'].map(kind=>[kind,'2025-03-28','2025-04-03']));
});
