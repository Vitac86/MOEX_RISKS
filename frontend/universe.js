'use strict';
// No external libraries. The Go side determines admissibility, cash flows and units.
let directory=new Map(), universeVersion=0;
let activeSelection='', pendingSelection=false, serial=0, retry, badRun=0;
const refOf=k=>directory.get(k)?.Spec;
const available=k=>!!refOf(k)?.Scale;
function proposed(code){
 const ppm=refOf(code)?.SuggestedPPM;
 return defaults[code]??(ppm?ppm/10000:null);
}
function freshLeg(code){return {code,lots:1,dir:1,rate:proposed(code)}}
function chooseSeries(positions,current,fn){
 const excluded=new Set(positions.filter(p=>p!==current).map(p=>p.code));
 const field=el('input');field.type='search';field.placeholder='Код, название или базовый актив';field.id='contractSearch';
 field.setAttribute('aria-label','Найти фьючерс');field.autocomplete='off';
 const list=el('div',undefined,'contract-pick'),stats=el('div',undefined,'muted');
 let kind='all';
 const nav=menu([['all','Все'],['perp','Вечные'],['term','С экспирацией'],['stars','Избранные']],kind,x=>{kind=x;for(const b of nav.children){b.classList.toggle('active',b.dataset.id===x);b.setAttribute('aria-pressed',String(b.dataset.id===x))}draw()});
 const draw=()=>{
  const q=field.value.trim().toUpperCase();
  list.replaceChildren();
  const options=codes.filter(k=>{
   const l=directory.get(k),spec=l.Spec;
   if(excluded.has(k)||!available(k)||kind==='perp'&&!spec.Perpetual||kind==='term'&&spec.Perpetual||kind==='stars'&&!register.Stars.includes(idOf(k)))return false;
   return !q||[k,l.Name,spec.Asset,byKey.get(idOf(k))?.Title].join(' ').toUpperCase().includes(q)
  }).sort((a,b)=>{
   const rank=k=>k.toUpperCase()===q?3:k.toUpperCase().startsWith(q)?2:0;
   return rank(b)-rank(a)||Number(held.has(idOf(b)))-Number(held.has(idOf(a)))||
    (byKey.get(idOf(b))?.Volume||0)-(byKey.get(idOf(a))?.Volume||0)||a.localeCompare(b)
  });
  stats.textContent='Доступно для выбора · '+fmt(options.length);
  if(!options.length)list.append(hint('Нет подходящих серий. Нужны код базового актива, срок и стоимость шага. Уже добавленные контракты скрыты.'));
  for(const k of options){
   const l=directory.get(k),sp=l.Spec;
   const btn=button('',()=>{$('modal').close();fn(k)},'pick-item');
   btn.dataset.code=k;
   const caption=el('span');caption.append(el('b',k),el('small',l.Name===k?sp.Asset:l.Name+' · '+sp.Asset));
   btn.append(caption,el('span',sp.Perpetual?'Вечный':date(sp.Expiry),sp.Perpetual?'plus':'muted'));
   list.append(btn);
  }
  list.scrollTop=0
 };
 draw();field.oninput=draw;
 field.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();list.querySelector('button')?.click()}};
 modal(current?'Выбрать контракт':'Добавить фьючерс',field,nav,stats,list);field.focus();
}
function seriesButton(p,legs,change){
 const btn=button('',()=>chooseSeries(legs,p,k=>{if(p.code!==k){p.code=k;p.rate=proposed(k);change()}}),'choose-contract');
 btn.append(el('b',p.code),el('span','⌄'));btn.setAttribute('aria-label','Выбрать контракт вместо '+p.code);return btn;
}
function describe(p,mode){
 const sp=refOf(p.code);
 if(!available(p.code))return el('small',directory.get(p.code)?.Issue||'Ожидаем параметры ISS','series-note minus');
 const label=sp.Perpetual?'Вечный':'До '+date(sp.Expiry);
 const suffix=mode==='FIX'&&!defaults[p.code]&&sp.SuggestedPPM&&p.rate===proposed(p.code)?' · ставка из ГО снимка':'';
 return el('small',label+' · '+sp.Asset+suffix,'series-note')
}
function researchNotes(){
 const nonFX=cfg.positions.filter(p=>!defaults[p.code]);
 $('factorOptions').hidden=!nonFX.length;
 $('fixedStep').value=cfg.fixedStep?'fixed':'';
 const custom=nonFX.map(p=>refOf(p.code)).filter(x=>x?.Scale);
 const withDiv=custom.filter(x=>x.Note).map(x=>x.Code);
 const text=[];
 if(custom.length){
   if(section==='stress'||cfg.fixedStep){
    text.push('Сценарий с фиксированной стоимостью пункта по снимку ISS. Прошлые курсы могут отличаться.');
   }else{
    text.push('Стоимость пункта по дням. Если дневного шага нет, оценка по открытым позициям ISS. Даты без данных исключаются.');
   }
   if(withDiv.length)text.push('Дивидендные поправки · '+withDiv.join(', ')+'. Учитываются только подтверждённые дни.');
 }
 const body=$('modelBasis');body.replaceChildren();body.hidden=!text.length;
 if(text.length){
  const more=button('Параметры',()=>showSpecs(cfg.positions),'link');
  body.append(el('span',text.join(' ')),more);
 }
}
function showSpecs(positions){
 const card=el('div');
 for(const p of positions){
  const sp=refOf(p.code);
  card.append(title(p.code));
  if(!sp?.Scale){card.append(hint('Нет условий расчёта'));continue}
  card.append(pair('Базовый актив',sp.Asset),pair('Стоимость пункта в снимке',quote(sp.Scale/100)+' ₽'),pair('Источник','ISS · '+(sp.SourceDay?date(sp.SourceDay):'валютный лот 1 000')),
   pair('Фандинг',sp.Perpetual?'SWAPRATE × '+fmt(sp.FundingScale/100):'Не применяется'));
  const info=statusInfo.Quotes.find(x=>x.Code===p.code);
  if(info)card.append(pair('История',date(info.First)+' — '+date(info.Last)),pair('Нет цены или фандинга',fmt(info.Gaps)),pair('Нет дневной стоимости пункта',fmt(info.FactorGaps||0)),pair('Нет поправки',fmt(info.AdjustGaps||0)));
 }
 modal('Параметры расчёта',hint('Цена в пунктах. Номинал контракта — цена × стоимость пункта. В дневном режиме используем исторический шаг либо объём открытых позиций в рублях, делённый на число открытых контрактов и расчётную цену. Это оценка. Неполные даты не заменяются сегодняшними значениями.'),card);
}
function modelFrom(items,capital){
 if(!items.length)return;
 const missing=items.filter(p=>!available(p.code));
 if(missing.length){modal('Нужны условия контракта',hint(missing.map(p=>p.code).join(', ')+'. Проверьте состав и дату снимка ISS. Портфель не изменён.'));return}
 const apply=()=>{
  $('modal').close();
  cfg={...cfg,positions:items,from:initial().from,to:'',common:false,fixedStep:false,level:cfg.level==='FIX'?'FULL':cfg.level};
  if(capital>0){cfg.mode='rub';cfg.rub=capital}
  view='year';$('filter').value='all';section='overview';result=null;controls();selectArea('research');goSection('overview');
 };
 if(cfg.positions.length>1||cfg.positions.some(p=>p.lots!==1||p.dir!==1)){
  modal('Заменить состав модели?',hint('Новый состав · '+items.map(p=>p.code+' × '+(p.lots*p.dir)).join(', ')+'. Журнал и сохранённый сценарий останутся без изменений.'),
  line(button('Отмена',()=>$('modal').close()),button('Заменить',apply,'primary')));
 }else apply();
}
async function getUniverse(){
 const version=++universeVersion;
 const data=await api.Universe();if(version!==universeVersion)return;
 const signature=()=>JSON.stringify([codes,cfg.positions.map(p=>{const sp=refOf(p.code);return [sp?.Asset,sp?.Expiry,sp?.FirstDay]})]);
 const old=signature();
 directory=new Map(Object.entries(data||{}));
 codes.splice(0,codes.length,...[...directory.keys()].filter(available).sort());
 if(old!==signature()&&statusInfo&&draft){
   renderPositions();drawBook();queue();
 }
}
function syncKey(){
 const ledger=[...new Set(register.Operations.map(o=>o.Key.split('/').pop()))].sort();
 return JSON.stringify([cfg.positions.map(p=>p.code).sort(),cfg.level,cfg.from,cfg.to,savedBook?.level,
   savedBook?.legs?.map(p=>p.code).sort(),ledger,statusInfo.Until,
   cfg.positions.map(p=>[refOf(p.code)?.Asset,refOf(p.code)?.Expiry]),savedBook?.legs?.map(p=>available(p.code)),
   ledger.filter(k=>refOf(k)?.Perpetual)])
}
function scheduleSelection(force=false){
 clearTimeout(rateTimer);
 const k=syncKey();
 if(!force&&k===activeSelection)return;
 pendingSelection=true;
 rateTimer=setTimeout(()=>{if(!busy)void syncSelection();else if(activeSelection!==syncKey())api.Cancel().catch(()=>{})},force?20:480)
}
async function syncSelection(){
 if(busy)return;
 busy=true;pendingSelection=false;
 const n=++serial;
 activeSelection=syncKey();
 const selected={Positions:cfg.positions.map(p=>({Code:p.code})),Level:cfg.level,From:cfg.from,To:cfg.to};
 const book=savedBook?.legs?.map(x=>x.code)||[];
 let ticks=0,previous='';
 clearTimeout(retry);
 notice('Проверяем историю выбранных серий…','progress');
 progressTimer=setInterval(async()=>{
  if(!busy||n!==serial)return;
  try{
   const msg=await api.Progress();
   if(!busy||n!==serial)return;
   if(msg)notice(msg,'progress');
   if(msg&&msg!==previous&&++ticks%5===0&&activeSelection===syncKey()){
     previous=msg;statusInfo=await api.Status();if(busy&&n===serial){queue();refreshSources();await revalue()}
   }
  }catch{}
 },850);
 try{
  const msg=await api.SyncSelection(selected,book,savedBook?.level||'FIX');
  if(activeSelection===syncKey()){
   notice(msg?.includes('Без доступных')?msg:'');badRun=0
  }
 }catch(e){
  if(activeSelection===syncKey()){
    notice('ISS · '+explain(e)+'. Сохранённые данные доступны. Повтор автоматический.');
    retry=setTimeout(()=>scheduleSelection(true),Math.min(15,2**badRun++)*60000)
  }
 }finally{
  clearInterval(progressTimer);
  try{
   statusInfo=await api.Status();refreshSources();queue();refreshBookAfterSync();await revalue()
  }catch(e){notice(explain(e))}
  busy=false;
  if(pendingSelection||syncKey()!==activeSelection)scheduleSelection(true)
 }
}
