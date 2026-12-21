// Optional offline UI logic checks. No browser, network or market data.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const app = fs.readFileSync(path.join(__dirname,'..','frontend','app.js'),'utf8');
const sandbox = {window:{addEventListener(){}},localStorage:{getItem(){return null}}};
vm.runInNewContext(app,sandbox);
const sorted = (rows,key,dir) => sandbox.sortRows(rows,{key,dir});

test('compare numeric kopecks before paging, with negative and tied values',()=>{
  const rows=Array.from({length:60},(_,i)=>({Min2:-i*1000}));
  rows[52].Min2=-3000000;
  rows[54].Min2=-3000000;
  const list=sorted(rows,'Min2',1);
  assert.equal(list[0],rows[52]);
  assert.equal(list[1],rows[54]);
  assert.equal(list.at(-1),rows[0]);
  assert.equal(sorted(rows,'Min2',-1)[0],rows[0]);
  assert.equal(rows[52].Min2,-3000000);
});

test('sort ISO dates across years, keeping missing hits last both ways',()=>{
  const rows=[{Hit2:''},{Hit2:'2026-01-02'},{Hit2:'2025-12-30'}];
  assert.deepEqual(sorted(rows,'Hit2',1),[rows[2],rows[1],rows[0]]);
  assert.deepEqual(sorted(rows,'Hit2',-1),[rows[1],rows[2],rows[0]]);
});

test('compare raw proportions, including zero and values with equal display rounding',()=>{
  const rows=[{Share:0.100031},{Share:0.100029},{Share:0}];
  assert.deepEqual(sorted(rows,'Share',1),[rows[2],rows[1],rows[0]]);
});
