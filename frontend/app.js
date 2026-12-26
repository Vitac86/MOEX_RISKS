'use strict';
const $ = id => document.getElementById(id);
const fmt = n => Number(n).toLocaleString('ru-RU');
const money = k => (k===0?0:k/100).toLocaleString('ru-RU',{minimumFractionDigits:2,maximumFractionDigits:2});
const pct = (n,total) => total ? (100*n/total).toFixed(2).replace('.',',')+'%' : '—';
const date = d => d ? d.split('-').reverse().join('.') : '—';
const defaults = {USDRUBF:15, EURRUBF:15, CNYRUBF:8};
const codes = Object.keys(defaults);
const el = (tag,text,classes) => {
  const x = document.createElement(tag);
  if(text!==undefined)x.textContent=text;
  if(classes)x.className=classes;
  return x;
};
const explain = e=>String(e?.message || e);
const key='moex-risks-v1';
const initial = () => ({
  mode:'pct', pct:20, rub:100000, level:'FULL', fixedStep:false, from:'2022-12-05', to:'',
  horizon:15, max:250, common:false,
  positions:[{code:'USDRUBF',dir:1,lots:1,rate:15}]
});
let cfg=initial(), api, statusInfo, result, configUsed, view='year', page=0, busy=false;
let requestId=0, timer, progressTimer, highlight=null;
try{
  const saved=JSON.parse(localStorage.getItem(key));
  if(saved?.positions?.length && saved.positions.every(p=>typeof p.code==='string'&&p.code.length<=100&&[1,-1].includes(p.dir))) cfg=saved;
}catch{ /* Local storage may be unavailable in a restricted webview. */ }

function tabs(id,value){
  $(id).querySelectorAll('button').forEach(b=>{
    const active=b.dataset.id===String(value);
    b.classList.toggle('active',active);
    b.setAttribute('aria-pressed',String(active));
  });
}
function tabHandler(id,fn){
  $(id).onclick=e=>{const v=e.target.closest('button')?.dataset.id; if(v)fn(v)};
}
function options(items,selected,change,label){
  const node=el('select'); node.setAttribute('aria-label',label);
  for(const [value,title] of items)node.add(new Option(title,value));
  node.value=selected;
  node.onchange=()=>change(node.value);
  return node;
}
function numeric(title,value,min,max,step,change){
  const lab=el('label',title), input=el('input');
  Object.assign(input,{type:'number',min,max,step,value});
  input.oninput=()=>change(input.valueAsNumber);
  lab.append(input);
  return lab;
}
function renderPositions(){
  const dst=$('positions'); dst.replaceChildren();
  cfg.positions.forEach((p,i)=>{
    const row=el('div',undefined,'position'),head=el('div',undefined,'line');
    const ticker=seriesButton(p,cfg.positions,()=>{renderPositions();queue()});
    const direction=options([['1','Лонг'],['-1','Шорт']],String(p.dir),v=>{
      p.dir=+v; direction.classList.toggle('short',p.dir<0);queue();
    },'Направление');
    direction.className='direction'+(p.dir<0?' short':'');
    head.append(ticker,direction);
    if(cfg.positions.length>1){
      const remove=el('button','×','close');
      remove.setAttribute('aria-label','Удалить '+p.code);
      remove.onclick=()=>{cfg.positions.splice(i,1);renderPositions();queue()};
      head.append(remove);
    }
    const fields=el('div',undefined,'pair');
    fields.append(numeric('Контракты',p.lots,1,statusInfo.MaxLots,1,v=>{p.lots=v;queue()}));
    if(cfg.level==='FIX'){
      fields.append(numeric('Ставка, %',p.rate??"",0.0001,500,'any',v=>{p.rate=v;queue()}));
    }else{
      const info=el('label','Источник');
      info.append(el('div','MR1 · ISS'));fields.append(info);
    }
    row.append(head,describe(p,cfg.level),fields);dst.append(row);
  });
  $('add').hidden=codes.every(k=>cfg.positions.some(p=>p.code===k));
  $('ratesNote').hidden=cfg.level==='FIX';
  $('ratesNote').replaceChildren();
}
function showRates(r){
  const note=$('ratesNote'),mode=configUsed.Level;
  note.hidden=mode==='FIX';
  note.replaceChildren();
  if(note.hidden)return;
  const a=r.Rates;
  if(mode==='FULL'){
    note.append(el('p','До 01.04.2025 берём базовую MR1, с этой даты — КПУР.'));
  }else if(!configUsed.From||configUsed.From<'2025-04-01'){
    note.append(el('p','Категории в модели доступны с 01.04.2025. Для ранних дат выберите «ISS · Вся история».'));
  }
  const coverage=(label,ready,total)=>{
    if(!total)return;
    const row=el('div',undefined,'line rate-coverage');
    row.append(el('span',label),el('b',fmt(ready)+' из '+fmt(total),ready<total?'rate-gap':''));
    note.append(row);
  };
  if(mode==='FULL')coverage('Базовая MR1',a.BaseReady,a.BaseDays);
  coverage(mode==='FULL'?'КПУР':'Сессии со ставкой',a.CategoryReady,a.CategoryDays);
  if(a.FirstGap)note.append(el('p','Первая недостающая ставка — '+a.GapCode+' за '+date(a.FirstGap)+'.','rate-gap'));
}
function controls(){
  tabs('mode',cfg.mode);tabs('max',cfg.max);tabs('view',view);
  $('cash').value=cfg[cfg.mode];$('unit').textContent=cfg.mode==='pct'?'%':'₽';
  for(const id of ['from','to','horizon','level'])$(id).value=cfg[id];
  $('common').checked=cfg.common;
  renderPositions(); queue();
}
function params(){
  const amt=cfg[cfg.mode];
  if(!Number.isFinite(amt)||amt<0.01||amt>(cfg.mode==='pct'?1000:statusInfo.MaxCash/100))throw Error(cfg.mode==='pct'?'Введите от 0,01 до 1 000% номинала.':'Введите сумму от 0,01 до '+fmt(statusInfo.MaxCash/100)+' ₽.');
  if(!Number.isInteger(cfg.horizon)||cfg.horizon<1||cfg.horizon>cfg.max)throw Error('Проверьте срок удержания.');
  if(Math.abs(Math.round(amt*100)-amt*100)>Math.max(0.0001,amt*100*Number.EPSILON))throw Error('Для капитала допустимо до двух знаков после запятой.');
  const positions=cfg.positions.map(p=>{
    if(!Number.isInteger(p.lots)||p.lots<1||p.lots>statusInfo.MaxLots)throw Error('Укажите от 1 до '+fmt(statusInfo.MaxLots)+' целых контрактов на инструмент.');
    if(cfg.level==='FIX'&&(!Number.isFinite(p.rate)||p.rate<0.0001||p.rate>500))throw Error('Ставка должна быть больше 0 и не выше 500%.');
    if(cfg.level==='FIX'&&Math.abs(Math.round(p.rate*10000)-p.rate*10000)>0.0001)throw Error('Для ставки допустимо до четырёх знаков после запятой.');
    return {Code:p.code,Lots:p.lots*p.dir,PPM:Math.round(p.rate*10000)||0};
  });
  return {Positions:positions,Level:cfg.level,From:cfg.from,To:cfg.to,
    Cash:cfg.mode==='rub'?Math.round(amt*100):0, DepositBP:cfg.mode==='pct'?Math.round(amt*100):0,
    Horizon:cfg.horizon,Max:cfg.max,Common:cfg.common,FixedStep:!!cfg.fixedStep};
}
function queue(){
  const id=++requestId;
  invalidateExtra();scheduleSelection();researchNotes();
  $('cashLabel').hidden=cfg.mode!=='rub'||!Number.isFinite(cfg.rub)||cfg.rub<1000||cfg.rub>statusInfo.MaxCash/100;
  if(!$('cashLabel').hidden)$('cashLabel').textContent=fmt(cfg.rub)+' ₽';
  $('lots').textContent=fmt(cfg.positions.reduce((s,p)=>s+(p.lots||0),0))+' контр.';
  clearTimeout(timer);
  timer=setTimeout(async()=>{
    try{
      const input=params();
      const model=await api.Calculate(input,'');
      if(id!==requestId)return;
      result=model;configUsed=input;page=0;highlight=null;
      $('invalid').hidden=true;$('result').hidden=false;
      try{localStorage.setItem(key,JSON.stringify(cfg));mirrorWorkspace()}catch{}
      render();
    }catch(err){
      if(id!==requestId)return;
      result=null;$('extra').replaceChildren();$('ratesNote').replaceChildren();$('range').textContent='Проверьте данные выбранных серий';$('asof').textContent='Нет расчёта';$('dataDot').classList.add('warn');
      $('invalid').textContent=explain(err);$('invalid').hidden=false;$('result').hidden=true;
    }
  },110);
}
function setDay(v){
  cfg.horizon=v;
  if(v>cfg.max&&v<=1000)cfg.max=[30,90,250,500,1000].find(x=>x>=v);
  tabs('max',cfg.max);queue();
}
function choose(v){$('horizon').value=v;setDay(v)}
function render(){
  const r=result,p=r.Curve[configUsed.Horizon-1];
  showRates(r);
  const missing=cfg.positions.filter(pos=>!statusInfo?.Quotes?.some(q=>q.Code===pos.code&&q.Count)).map(pos=>pos.code);
  $('asof').textContent=r.LastComplete?'Данные по '+date(r.LastComplete):'Источники данных';
  $('dataDot').classList.toggle('warn',!r.LastComplete||r.LastComplete!==r.LastDate||r.LastComplete<statusInfo?.Until||!!r.Rates.FirstGap);
  $('range').textContent=(r.Sessions?date(r.FirstDate)+' — '+date(r.LastDate)+'  ·  '+fmt(r.Sessions)+' сесс.':'Нет сессий')+
    (cfg.level==='FIX'?'  ·  Ручные ставки':'  ·  '+$('level').selectedOptions[0].textContent)+
    (configUsed.Common?'  ·  Единая выборка на '+fmt(configUsed.Max)+' сесс.':'');
  $('base').textContent=fmt(p.Base);
  $('excluded').textContent='Пропуски '+fmt(p.Missing)+' · Мало средств '+fmt(p.Unfunded);
  $('first').textContent=pct(p.First,p.Base);$('second').textContent=pct(p.Second,p.Base);
  $('count1').textContent=p.Base?fmt(p.First)+' из '+fmt(p.Base)+' входов':'Нет доступных входов';
  $('count2').textContent=p.Base?fmt(p.Second)+' из '+fmt(p.Base)+' входов':'Нет доступных входов';
  const need=configUsed.Common?configUsed.Max:p.Day;
  const selection=configUsed.Common
    ? 'У всех точек одни и те же даты входа с историей на '+fmt(need)+' торг. дн.'
    : 'Для каждого срока берём все входы с полными данными на этот срок.';
  const math=r.Sessions>need
    ? fmt(r.Sessions)+' − '+fmt(need)+(p.Missing?' − '+fmt(p.Missing)+' с пропусками':'')+(p.Unfunded?' − '+fmt(p.Unfunded)+' без покрытия':'')+' = '+fmt(p.Base)+'.'
    : 'Нужно сессий с учётом даты входа — '+fmt(need+1)+'.';
  $('sample').textContent=selection+' Число входов для срока '+fmt(p.Day)+' торг. дн. — '+math;
  $('outcomes').hidden=!p.Base;
  $('periodLabel').textContent=p.Day===1?'Первый день':'С 1-го по '+fmt(p.Day)+'-й день';
  $('safe').textContent=fmt(p.Base-p.First);
  $('only1').textContent=fmt(p.First-p.Second);
  $('both').textContent=fmt(p.Second);
  if(r.Sessions>1&&r.Sessions<=configUsed.Max)$('sample').textContent+=' Длина истории ограничивает график до '+fmt(r.Sessions-1)+' торг. дн.';
  const margin=p.Base+p.Unfunded
    ? 'Модельное ГО на входе по полным периодам до проверки капитала — '+money(r.MinEntryMargin)+(r.MaxEntryMargin!==r.MinEntryMargin?'–'+money(r.MaxEntryMargin):'')+' ₽. '
    : '';
  $('foot').textContent=margin+'Частоты рассчитаны по дневным фиксациям. Соседние периоды перекрываются. Требования брокера могут отличаться.';
  let reason='';
  if(missing.length) reason='Нет истории '+missing.join(', ')+'. Ожидаем автоматического обновления ISS.';
  else if(!p.Base){
    if(r.Sessions<=need)reason=configUsed.Common?'Недостаточно сессий для единой выборки. Уменьшите максимум графика или отключите единую выборку.':'Для этого срока мало сессий. Сократите срок или расширьте период данных.';
    else {
      if(p.Unfunded)reason='На всех датах с полными данными капитал ниже модельного ГО. Минимальное ГО для входа — '+money(r.MinEntryMargin)+' ₽.'+
        (configUsed.Cash?' Не хватает как минимум '+money(r.MinEntryMargin-configUsed.Cash)+' ₽.':'');
      if(p.Missing)reason+=(reason?' ':'')+'Есть пропуски в данных портфеля.'+(r.Rates.FirstGap?' Ставки запрашиваются автоматически.':'');
    }
  }else if(!r.LastComplete||r.LastComplete<r.LastDate){
    reason='Часть последних сессий исключена из-за неполных данных портфеля.';
  }else if(r.Rates.FirstGap&&p.Missing){
    reason='Ставки есть не за все сессии. В частотах учтены только входы с полными данными за весь срок.';
  }
  const coverage=cfg.positions.map(x=>statusInfo.Quotes.find(q=>q.Code===x.code)).filter(Boolean);
  if(p.Missing||!r.Sessions){
    const lack=coverage.filter(x=>x.FactorGaps&&!cfg.fixedStep).map(x=>x.Code);
    const div=coverage.filter(x=>x.AdjustGaps).map(x=>x.Code);
    if(lack.length)reason+=' В истории '+lack.join(', ')+' есть дни без оценки шага. Доступен отдельный сценарий с фиксированным шагом.';
    if(div.length)reason+=' Проверьте дивидендные поправки для '+div.join(', ')+'.';
  }
  $('invalid').hidden=!reason;$('invalid').textContent=reason;
  const noData=!r.Curve.some(point=>point.Base);
  $('plot').classList.toggle('empty',noData);
  document.querySelector('.axis').hidden=noData;
  plot();renderTable();renderSection();
}

function chartLimit(requested,sessions){return Math.max(1,Math.min(requested,sessions-1))}
function plot(){
  if(!result||!configUsed)return;
  const svg=$('chart'),w=svg.clientWidth,h=svg.clientHeight;
  if(!w||!h)return;
  const l=46,r=w-17,t=12,b=h-27,max=chartLimit(result.Curve.length,result.Sessions),data=result.Curve.slice(0,max);
  const x=d=>max===1?(l+r)/2:l+(r-l)*(d-1)/(max-1);
  const peak=Math.max(...data.map(p=>p.Base?100*p.First/p.Base:0));
  const ceiling=[5,10,20,25,50,75,100].find(v=>v>=peak)||100;
  const y=v=>b-(b-t)*v/ceiling;
  svg.replaceChildren();svg.setAttribute('viewBox','0 0 '+w+' '+h);
  function node(tag,attrs,label){
    const e=document.createElementNS('http://www.w3.org/2000/svg',tag);
    for(const [key,val] of Object.entries(attrs))e.setAttribute(key,val);
    if(label!==undefined)e.textContent=label;
    svg.append(e);return e;
  }
  const line=(x1,y1,x2,y2,stroke)=>node('line',{x1,y1,x2,y2,stroke});
  const label=(x,y,text,anchor='middle')=>node('text',{x,y,fill:'#61748c','font-size':11,'text-anchor':anchor},text);
  if($('plot').classList.contains('empty')){
    label(w/2,h/2,'Нет допустимых входов для графика');
    svg.onpointermove=svg.onpointerleave=svg.onclick=null;
    $('tip').hidden=true;
    return;
  }
  for(let i=0;i<=5;i++){
    const value=ceiling*i/5;
    line(l,y(value),r,y(value),'#e3eaf3');
    label(l-8,y(value)+4,value+'%','end');
  }
  const step=[1,2,5,10,15,20,25,30,50,100,125,200,250].find(n=>n>=(max-1)*53/(r-l))||250;
  label(x(1),b+20,'1');
  for(let d=step;d<max;d+=step){
    if(x(d)-l>24 && r-x(d)>35)label(x(d),b+20,d);
  }
  if(max>1)label(r,b+20,max);
  const series=[['First','#245bec'],['Second','#d6502e']];
  for(const [key,color] of series){
    let d='',pen=false;
    for(const p of data){
      if(!p.Base){pen=false;continue}
      d+=(pen?'L':'M')+x(p.Day).toFixed(2)+' '+y(p[key]*100/p.Base).toFixed(2);
      pen=true;
    }
    if(max===1&&data[0].Base)node('circle',{cx:x(1),cy:y(data[0][key]*100/data[0].Base),fill:color,r:3});
    node('path',{d,fill:'none',stroke:color,'stroke-width':2.7,'stroke-linecap':'round','stroke-linejoin':'round'});
  }
  const rule=line(0,t,0,b,'#7c90ae');rule.setAttribute('stroke-dasharray','4 4');
  const points=series.map(([,fill])=>node('circle',{fill,r:4.5,stroke:'#fff','stroke-width':2}));
  const tip=$('tip');
  function mark(d,hover){
    const p=data[d-1];const xx=x(d);
    if(!p){rule.setAttribute('x1',-20);rule.setAttribute('x2',-20);points.forEach(c=>c.setAttribute('cy',-20));tip.hidden=true;return}
    rule.setAttribute('x1',xx);rule.setAttribute('x2',xx);
    series.forEach(([key],i)=>{
      points[i].setAttribute('cx',xx);
      points[i].setAttribute('cy',p.Base?y(p[key]*100/p.Base):-20);
    });
    tip.hidden=!hover;
    if(hover){
      const row=(name,n)=>el('div',name+' · '+fmt(n)+' из '+fmt(p.Base)+'  ('+pct(n,p.Base)+')');
      tip.replaceChildren(el('b',d===1?'Первый день после входа':'С 1-го по '+fmt(d)+'-й день'));
      if(p.Base)tip.append(row('НПР1 < 0',p.First),row('НПР2 < 0',p.Second));
      else tip.append(el('div','Нет допустимых входов'));
      tip.style.left=(xx+tip.offsetWidth+15>w?xx-tip.offsetWidth-12:xx+12)+'px';
      tip.style.top='12px';
    }
  }
  const day=e=>Math.min(max,Math.max(1,1+Math.round((e.clientX-svg.getBoundingClientRect().left-l)*(max-1)/(r-l))));
  svg.onpointermove=e=>{highlight=day(e);mark(highlight,true)};
  svg.onpointerleave=()=>{highlight=null;mark(configUsed.Horizon,false)};
  svg.onclick=e=>choose(day(e));
  mark(highlight||configUsed.Horizon,!!highlight);
}

function table(node,headers,rows){
  const head=el('thead'), line=el('tr'), body=el('tbody');
  for(const name of headers)line.append(el('th',name));
  head.append(line);
  for(const items of rows){
    const tr=el('tr');
    for(const value of items){
      const td=el('td');
      if(value instanceof Node)td.append(value);
      else{
        td.textContent=value;
        if(String(value).startsWith('-'))td.className='negative';
      }
      tr.append(td);
    }
    body.append(tr);
  }
  node.replaceChildren(head,body);
}
const columns={
  list:[['Date','Вход'],['End','Конец срока'],['Capital','Капитал, ₽'],['Hit1','Первый НПР1 < 0'],['Hit2','Первый НПР2 < 0'],['Min2','Мин. за срок, ₽']],
  year:[['Year','Год входа'],['n','Входы'],['a','НПР1 < 0'],['Share1','Доля НПР1'],['b','НПР2 < 0'],['Share2','Доля НПР2']]
};
const defaultOrders=()=>({list:{key:'Date',dir:-1},year:{key:'Year',dir:1}});
let orders=defaultOrders();

// Sort original amounts, dates and ratios. Missing crossings stay at the end.
function sortRows(rows,{key,dir}){
  return rows.slice().sort((a,b)=>{
    const x=a[key],y=b[key];
    const missingX=x==null||x==='',missingY=y==null||y==='';
    if(missingX||missingY)return Number(missingX)-Number(missingY);
    return x===y?0:(x<y?-dir:dir);
  });
}
function sortHeaders(dst){
  const current=orders[view];
  columns[view].forEach(([key,name],i)=>{
    const th=dst.tHead.rows[0].cells[i],active=key===current.key;
    th.scope='col';
    if(active)th.setAttribute('aria-sort',current.dir===1?'ascending':'descending');
    const btn=el('button',name,'sort'),dir=active?-current.dir:1;
    const arrow=el('span',active?(current.dir===1?'↑':'↓'):'↕');
    arrow.setAttribute('aria-hidden','true');
    btn.append(arrow);
    btn.dataset.key=key;
    btn.title=(key==='End'?'Последняя сессия наблюдения. ':'')+'Сортировать '+(dir===1?'по возрастанию':'по убыванию');
    btn.onclick=()=>{
      orders[view]={key,dir};
      page=0;
      renderTable();
      dst.tHead.rows[0].cells[i].querySelector('button').focus({preventScroll:true});
    };
    th.replaceChildren(btn);
  });
}
function renderTable(){
  if(!result)return;
  const list=result.Entries, dst=$('detail');
  const headers=columns[view].map(([,name])=>name);
  $('filter').hidden=view!=='list';$('pager').hidden=true;
  $('tableHorizon').textContent='Срок наблюдения · '+fmt(configUsed.Horizon)+' торг. дн.';
  if(view==='year'){
    const years=new Map();
    for(const row of list){
      const y=row.Date.slice(0,4);
      if(!years.has(y))years.set(y,{Year:y,n:0,a:0,b:0});
      const v=years.get(y);
      v.n++;if(row.Hit1)v.a++;if(row.Hit2)v.b++;
    }
    const items=Array.from(years.values(),v=>({...v,Share1:v.a/v.n,Share2:v.b/v.n}));
    table(dst,headers,sortRows(items,orders.year).map(v=>
      [v.Year,fmt(v.n),v.a,pct(v.a,v.n),v.b,pct(v.b,v.n)]));
  }else{
    const f=$('filter').value;
    const filters={all:()=>true,a:e=>e.Hit1,b:e=>e.Hit2,only1:e=>e.Hit1&&!e.Hit2,none:e=>!e.Hit1};
    const items=sortRows(list.filter(filters[f]),orders.list);
    const pages=Math.ceil(items.length/25);
    page=Math.max(0,Math.min(page,pages-1));
    table(dst,headers,items.slice(page*25,(page+1)*25).map(e=>{
      const link=el('button',date(e.Date),'link');
      link.onclick=()=>journal(e);
      return [link,date(e.End),money(e.Capital),date(e.Hit1),date(e.Hit2),money(e.Min2)];
    }));
    $('pager').hidden=pages<=1;
    $('page').textContent=(page+1)+' / '+pages;
    $('prev').disabled=!page;$('next').disabled=page>=pages-1;
  }
  sortHeaders(dst);
  if(!dst.tBodies[0].rows.length){
    const cell=el('td','Нет входов');cell.colSpan=headers.length;
    dst.tBodies[0].insertRow().append(cell);
  }
  dst.parentElement.scrollTop=0;
}
function modal(title,...body){
  $('modalTitle').textContent=title;
  $('modalBody').replaceChildren(...body);
  if(!$('modal').open)$('modal').showModal();
}
async function journal(e){
  try{
    const snapshot=configUsed;
    const res=await api.Calculate(snapshot,e.Date);
    const current=res.Entries.find(v=>v.Date===e.Date);
    if(!current||JSON.stringify(current)!==JSON.stringify(e)){
      queue();throw Error('Данные изменились во время обновления. Откройте дату повторно.');
    }
    tradeJournal(res,current,snapshot);
  }catch(err){modal('Журнал недоступен',el('p',explain(err)))}
}
function help(){
  if(area!=='research'){deskHelp();return}
  modal('Как читать расчёт',
    el('h3','Что показывает кривая'),
    el('p','Каждая точка отвечает на вопрос, у какой доли входов за первые N торговых дней хотя бы раз не хватало средств. Синяя линия показывает нехватку полного модельного ГО, оранжевая — половины ГО. Нарушение на третий день учитывается и на сроке 15 дней, даже если на четвёртый день средства восстановились.'),
    el('p','Повторные нарушения не увеличивают счётчик. Все случаи НПР2 < 0 уже включены в НПР1 < 0. Под графиком входы разделены на три непересекающиеся группы. Щелчок по группе открывает даты.'),
    el('p','По умолчанию у каждой точки своя база. Из-за смены дат доля может снизиться. В режиме «Единая выборка» данные должны быть полными до конца графика. Тогда набор входов неизменен и обе кривые могут только расти или оставаться на месте. Режим также меняет карточки и таблицу.'),
    el('h3','Результат сделки'),
    el('p','Полный условный выход по расчётной цене первой сессии с НПР2 < 0 или по цене конца срока. Включён фандинг за день выхода. В журнале можно отдельно посмотреть, что было бы без выхода. Минимум НПР2 в обзоре охватывает весь срок.'),
    el('p','В результате сделки положительный вклад фандинга означает поступление. Расход в разделе «Фандинг» имеет противоположный знак. Годовая оценка линейная, отнесена к капиталу на входе. Комиссии и проскальзывание не моделируются.'),
    el('h3','Подбор капитала'),
    el('p','Для заданного риска используется один набор всех полных периодов. Капитал в рублях должен покрыть вход на каждую дату. Для каждого входа вычисляется минимальная сумма, достаточная, чтобы ни разу не уйти ниже половины ГО. Объём подбирается для целого числа наборов контрактов в исходной пропорции.'),
    el('h3','Открытые позиции и стресс-тест'),
    el('p','История учитывает начисления после входа по последний опубликованный день в базе. LAST — отдельная оценка по последним сделкам. Ставка ISS берётся за дату оценки по состоянию на время снимка ISS. Критическая цена меняет один инструмент при неизменных ставках, накопленном фандинге и остальных ценах. В стресс-тесте задаётся одновременный сдвиг цен и ставок и дополнительный фандинг на основе последнего дня.'),
    el('h3','Условия входа'),
    el('p','В выбранный день сразу открываются все позиции по расчётным ценам. Используются только отдельные серии RFUD. Позиции не переносятся на следующую экспирацию. Капитал задаётся в рублях либо как процент от суммы абсолютных номиналов. В последнем случае он меняется с датой входа.'),
    el('h3','Маржа и фандинг'),
    el('p','Маржа позиции равна абсолютному количеству контрактов × стоимость пункта × расчётная цена × ставка. Стоимость пункта в режиме снимка равна STEPPRICE / MINSTEP и фиксируется на весь расчёт. Дневная оценка использует только значения соответствующей сессии. Для трёх валютных вечников стоимость пункта равна 1 000 ₽. Используется ваша постоянная ставка или MR1 за конкретный день. Берётся последняя запись ISS не позднее 23:59:59 торговой даты.'),
    el('p','«ISS · Вся история» объединяет базовую MR1 из limits до 01.04.2025 и MR1 для КПУР из rclimits с 01.04.2025. Источник меняется в день перехода даже для уже открытой позиции. Ранний период моделируется по базовой ставке без присвоения категории. Для отдельных категорий расчёт начинается с 01.04.2025. Счётчики под выбором ставки показывают сессии, в которых она известна для всех позиций. Пропуски не заполняются.'),
    el('p','По вечным контрактам фандинг начисляется со следующей сессии. Дневной результат равен количеству со знаком × (изменение расчётной цены × стоимость пункта дня − SWAPRATE × лот + дивидендная поправка на контракт). По BTCUSDF и ETHUSDF множитель фандинга равен единице. Для обычных серий фандинг не применяется. Положительная ставка уменьшает средства лонга. Отсутствие значения исключает затронутые периоды, ноль допустим.'),
    el('p','НПР1 равен средствам минус сумма модельного ГО. Для НПР2 вычитается половина этой суммы. Условие события строго ниже нуля. Нет корректировок за концентрацию, межконтрактных скидок, комиссий, пополнений, заявок и фактического исполнения брокером. Результат оценочный, особенно для крупных позиций.'),
    el('h3','Выборка'),
    el('p','Каждая дата входа задаёт один сценарий. Срок N означает N следующих сессий после входа. «Конец срока» показывает дату последней проверки. Возможные даты выхода отдельно не перебираются. В знаменателе все входы, для которых достаточно стартовых средств и известны данные на весь срок. В числителе входы с нарушением хотя бы в одну из этих сессий. Одна дата может попасть в оба числителя. Соседние периоды перекрываются.'),
    el('p','Внутри периода выбранных серий календарь сверяется с известными датами других контрактов RFUD. Пропуск любой необходимой сессии исключает вход из расчёта. Если день отсутствует во всех ответах ISS, пропуск может остаться незамеченным. Единая выборка фиксирует набор входов по максимальному сроку графика.'),
    el('p','В таблице нажмите заголовок, чтобы отсортировать все отобранные строки. Повторное нажатие меняет направление. Нажмите дату входа, чтобы открыть дневной журнал. По горизонтальной оси графика можно выбрать срок щелчком. Частота по истории не прогнозирует вероятность ликвидации.','note'));
}
function sources(){
  const tbl=el('table');
  table(tbl,['Контракт','Начало','По дату','Дней','Цена / фандинг¹','Шаг¹','Дивиденды¹'],
    [...statusInfo.Quotes].sort((a,b)=>a.Code.localeCompare(b.Code)).map(q=>[q.Code,date(q.First),date(q.Last),q.Count,q.Gaps,q.FactorGaps||0,q.AdjustGaps||0]));
  modal('Источники и обновление · 0.7.0',sourceStatus(),pair('Серий для анализа, включая сохранённые',fmt(codes.length)),el('h3','Дневные данные в кэше'),tbl,
   hint('¹ Число сессий с пропусками по каждому виду данных. Для новой серии история загружается при выборе в анализе или добавлении контракта в журнал.'),
   pair('Дат с базовой MR1 до 01.04.2025 · limits',fmt(statusInfo.BaseRates)),
   pair('Дат со ставками по категориям с 01.04.2025 · rclimits',fmt(statusInfo.Rates)),
   hint('Здесь учтены даты хотя бы с одной ставкой. Покрытие по выбранным позициям указано в разделе «Анализ риска». Недостающие ставки запрашиваются автоматически. История загружается по вчерашнее число по Москве. Данные портфеля хранятся локально.'));
}
function notice(text,kind=''){
  $('notice').className=kind;
  $('notice').textContent=text;
  $('notice').hidden=!text;
}
let rateTimer;
async function boot(){
  api=window.go?.main?.App;
  if(!api){notice('Откройте приложение MOEX Risks. Прямому запуску HTML недоступна локальная база.');return}
  statusInfo=await api.Status();
  $('help').onclick=help;$('data').onclick=sources;
  $('modal').querySelector('.close').onclick=()=>$('modal').close();

  await getUniverse();await restoreWorkspace();initTools();initWatch();

  $('reset').onclick=()=>{cfg=initial();orders=defaultOrders();view='year';$('filter').value='all';controls()};
  tabHandler('mode',value=>{cfg.mode=value;controls()});
  tabHandler('max',value=>{cfg.max=+value;cfg.horizon=Math.min(cfg.horizon,cfg.max);controls()});
  tabHandler('view',value=>{view=value;tabs('view',view);page=0;renderTable()});
  $('add').onclick=()=>chooseSeries(cfg.positions,null,k=>{cfg.positions.push(freshLeg(k));renderPositions();queue()});
  $('fixedStep').onchange=e=>{cfg.fixedStep=e.target.value==='fixed';queue()};
  $('cash').oninput=e=>{cfg[cfg.mode]=e.target.valueAsNumber;queue()};
  $('level').onchange=e=>{cfg.level=e.target.value;renderPositions();queue()};
  $('horizon').oninput=e=>setDay(e.target.valueAsNumber||0);
  $('minus').onclick=()=>choose(Math.max(1,(cfg.horizon||1)-1));
  $('plus').onclick=()=>choose(Math.min(1000,(cfg.horizon||0)+1));
  $('common').onchange=e=>{cfg.common=e.target.checked;queue()};
  for(const id of ['from','to'])$(id).onchange=e=>{cfg[id]=e.target.value;queue()};
  $('all').onclick=()=>{cfg.from=initial().from;cfg.to='';controls()};
  $('since').onclick=()=>{cfg.from='2025-04-01';cfg.to='';controls()};
  $('outcomes').onclick=e=>{
    const f=e.target.closest('button')?.dataset.filter;
    if(!f)return;
    $('filter').value=f;view='list';tabs('view',view);page=0;renderTable();
    $('filter').scrollIntoView({block:'center'});
  };
  $('filter').onchange=()=>{page=0;renderTable()};
  $('prev').onclick=()=>{page--;renderTable()};
  $('next').onclick=()=>{page++;renderTable()};
  new ResizeObserver(plot).observe($('chart'));
  await initDesk();controls();scheduleSelection(true);
  setInterval(()=>{if(!busy)scheduleSelection(true)},30*60000);
}
window.addEventListener('load',()=>boot().catch(err=>{$('syncAlert').hidden=false;$('syncAlert').textContent=explain(err)}));
