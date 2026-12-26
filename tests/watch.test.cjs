const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');

function browser(){
 const stored=new Map(),copies=[];
 const fixture=vm.createContext({localStorage:{
  getItem:k=>stored.has(k)?stored.get(k):null,
  setItem:(k,v)=>stored.set(k,v)
 },api:{
  Workspace:async()=>JSON.stringify({model:{positions:[{code:'USDRUBF',dir:1}]},book:{legs:[{code:'ZZ',dir:-1}]}}),
  SaveWorkspace:async raw=>copies.push(JSON.parse(raw))
 },key:'model',bookKey:'book',cfg:{},explain:String});
 const run=expr=>vm.runInContext(expr,fixture);
 run(fs.readFileSync(path.join(__dirname,'..','frontend','watch.js'),'utf8'));
 return {run,stored,copies,fixture};
}
test('restore missing records without overwriting a newer model or adding real trades',async()=>{
 const {stored,run,copies}=browser();
 stored.set('model',JSON.stringify({positions:[{code:'OTHER',dir:1}]}));
 await run('restoreWorkspace()');await run('mirrorQueue');
 assert.equal(copies[0].model.positions[0].code,'OTHER');
 assert.equal(copies[0].book.legs[0].code,'ZZ');
 assert.deepEqual([...stored.keys()],['model','book']);
 stored.delete('book');
 await run('mirrorWorkspace();mirrorQueue');
 assert.equal(copies[1].book,null);
 await run('mirrorWorkspace();mirrorQueue');
 assert.equal(copies.length,2);
});
test('failed mirror retries with current settings, including newly recovered data',async()=>{
 const {run,fixture}=browser();
 const save=fixture.api.SaveWorkspace;
 fixture.api.SaveWorkspace=async()=>{throw Error('unavailable')};
 await run('restoreWorkspace()');await run('mirrorQueue');
 assert.match(run('mirrorIssue'),/unavailable/);
 assert.equal(run('cfg.positions[0].code'),'USDRUBF');
 fixture.api.SaveWorkspace=save;
 await run('mirrorWorkspace();mirrorQueue');
 assert.equal(run('mirrorIssue'),'');
});
test('ISS rate renderer converts fractions once and distinguishes zero and a gap',()=>{
 const {run}=browser();
 assert.equal(run('rateLabel(0.155001)'),'15,5001%');
 assert.equal(run('rateLabel(0)'),'0%');
 assert.equal(run('rateLabel(null)'),'—');
});
