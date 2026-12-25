const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const script=['app.js','universe.js'].map(file=>fs.readFileSync(path.join(__dirname,'..','frontend',file),'utf8')).join('\n');

function selection(){
 const requests=[],timers=new Map(),events=[];
 const s=vm.createContext({
   window:{addEventListener(){}},localStorage:{getItem(){return null}},
   setTimeout(fn,ms){timers.set(fn,ms);return fn},clearTimeout(fn){timers.delete(fn)},
   setInterval(){},clearInterval(){},events,
   savedBook:{level:'H',legs:[{code:'SBERF',lots:9,price:150}]},
   register:{Operations:[]},
   capture:{
     SyncSelection:async(...args)=>{requests.push(JSON.parse(JSON.stringify(args)));return ''},
     Status:async()=>({Until:'2025-04-04'})
   }
 });
 const run=q=>vm.runInContext(q,s);
 run(script);
 run("api=capture;statusInfo={Until:'2025-04-04'};notice=t=>events.push(t);queue=refreshSources=refreshBookAfterSync=revalue=()=>{};cfg.from='2025-03-28';cfg.to='2025-04-03';");
 const advance=async()=>{
   for(const fn of [...timers.keys()]){timers.delete(fn);fn()}
   await new Promise(ok=>setImmediate(ok))
 };
 return {requests,run,timers,advance,events};
}

test('automatically sync only selected symbols, date bounds and rate modes',async()=>{
 const {requests,run,advance}=selection();
 for(const mode of ['FIX','H','FULL','FULL']){
   run("cfg.level='"+mode+"';scheduleSelection()");await advance()
 }
 run("cfg.positions[0].lots=25000;cfg.positions[0].dir=-1;cfg.horizon=90;scheduleSelection()");await advance();
 assert.deepEqual(requests,['FIX','H','FULL'].map(Level=>[{Positions:[{Code:'USDRUBF'}],Level,From:'2025-03-28',To:'2025-04-03'},['SBERF'],'H']));
 run("cfg.positions.push(freshLeg('BRF7'));scheduleSelection();cfg.positions.push(freshLeg('MXH7'));scheduleSelection()");await advance();
 assert.equal(requests.length,4);
 assert.deepEqual(requests.at(-1)[0].Positions,[{Code:'USDRUBF'},{Code:'BRF7'},{Code:'MXH7'}]);
 run("register.Operations.push({Key:'forts/RFUD/IMOEXF',Lots:5});scheduleSelection()");await advance();
 assert.equal(requests.length,5);
 run("savedBook=null;scheduleSelection()");await advance();
 assert.deepEqual(requests.at(-1).slice(1),[[],'FIX'])
});

test('a network failure schedules an automatic retry, preserving the selection',async()=>{
 const {run,advance,timers,events}=selection();
 run("api.SyncSelection=async()=>{throw Error('HTTP 503')};scheduleSelection()");await advance();
 assert.match(events.at(-1),/HTTP 503/);
 assert.deepEqual([...timers.values()],[60000]);
 assert.equal(run('busy'),false);
 run("api.SyncSelection=async()=>''");await advance();await advance();
 assert.equal(events.at(-1),'');assert.equal(timers.size,0)
});

test('the graph ends at the final possible holding period and labels short series',()=>{
 const {run}=selection();
 assert.equal(run("chartLimit(250,115)"),114);
 assert.equal(run("chartLimit(250,2)"),1);
 assert.equal(run("chartLimit(90,380)"),90);
 assert.equal(run("chartLimit(1000,0)"),1)
});
