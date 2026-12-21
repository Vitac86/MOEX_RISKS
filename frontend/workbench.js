'use strict';
// Amounts use the same integer kopecks as the Go engine. Only formatting,
// filtering and chart layout are done here.
const rub=k=>money(k)+' ₽';
const price=k=>(k/100000).toLocaleString('ru-RU',{maximumFractionDigits:5,minimumFractionDigits:2});
const percent=n=>n.toLocaleString('ru-RU',{minimumFractionDigits:2,maximumFractionDigits:2})+'%';
const pnlColor=n=>n<0?'minus':n>0?'plus':'';
const block=(...children)=>{const box=el('div',undefined,'panel');box.append(...children);return box};
const title=s=>el('h2',s), hint=s=>el('p',s,'work-note');
const pair=(label,value)=>{const x=el('div',label,'stats-row');x.append(el('b',value));return x};
function button(text,action,style=''){
 const b=el('button',text,style);b.onclick=action;return b;
}
function line(...items){const x=el('div',undefined,'line');x.append(...items);return x}
function kpis(...values){
 const row=el('div',undefined,'kpis');
 for(const [name,value,note='',tone=''] of values){
  const c=el('article');
  c.append(el('div',name),el('strong',value,tone+(String(value).length>15?' long':'')),el('small',note));
  row.append(c);
 }
 return row;
}
function grid(headers,rows){
 const sc=el('div',undefined,'scroll'),t=el('table');sc.append(t);table(t,headers,rows);return sc;
}
function fold(label,content){const d=el('details');d.append(el('summary',label),content);return d}
function menu(list,value,fn){
 const box=el('div',undefined,'tabs');
 for(const [id,label] of list){
  const b=button(label,()=>fn(id),id===value?'active':'');
  b.setAttribute('aria-pressed',String(id===value));b.dataset.id=id;box.append(b);
 }
 return box;
}

let section='overview',part='profit',extraId=0,tradePage=0,tradeFilter='all',tradeSort={key:'Date',dir:-1};
let planTarget=5,planBudget=null;
function invalidateExtra(){extraId++}
function initTools(){
 tabHandler('sections',goSection);
 initBook();
}
function goSection(id){
 section=id;tabs('sections',id);
 $('lab').hidden=id==='book';$('tracking').hidden=id!=='book';
 if(id==='book'){renderBook();return}
 renderSection();
 if(id==='overview')requestAnimationFrame(plot);
}
function renderSection(){
 const id=++extraId;
 if(section==='book')return;
 const main=section==='overview';
 $('result').hidden=!main||!result;
 $('extra').hidden=main;
 $('extra').replaceChildren();
 $('lab').querySelector('.top h1').textContent=({overview:'Риск портфеля',trades:'Результаты сделок',capital:'Подбор капитала',stress:'Стресс-тест'})[section];
 $('lab').querySelector('.horizon').hidden=section==='stress';
 if(!result)return;
 const p=result.Curve[configUsed.Horizon-1];
 $('invalid').hidden=!main&&section!=='trades'||!$('invalid').textContent;
 if(section==='trades'&&p.Base){tradePage=0;showTrades()}
 if(section==='capital')showPlan(id);
 if(section==='stress')showStress();
}
function tradeJournal(res,e,conf){
 const card=kpis(['Капитал',rub(e.Capital),'Номинал '+rub(e.Gross)],['Условный выход',date(e.Exit),'День '+e.ExitDay+' · '+(e.Hit2?'НПР2 < 0':'конец срока')],['Результат',rub(e.PnL),percent(e.Return)+' от капитала',pnlColor(e.PnL)]);
 const legs=grid(['Контракт','Кол-во','Вход','Выход','Безубыток','Цена Δ, ₽','Вклад фандинга, ₽','Итог, ₽'],res.Legs.map(f=>
 [f.Code,f.Lots,price(f.Open),price(f.Close),price(f.BreakEven),money(f.Move),money(-f.Funding),money(f.PnL)]));
 const box=el('div'),lab=el('label',undefined,'inline'),check=el('input');check.type='checkbox';
 lab.append(check,el('span','Показать гипотетические дни после выхода'));lab.hidden=e.ExitDay===conf.Horizon;
 const fill=()=>{
  const path=res.Path.filter(d=>d.Day<=e.ExitDay||check.checked);
  const daily=grid(['День','Дата','Цена Δ, ₽','Вклад фандинга, ₽','Средства, ₽','ГО, ₽','НПР1, ₽','НПР2, ₽'],path.map(d=>
    [d.Day,date(d.Date),money(d.Move),money(-d.Funding),money(d.Equity),money(d.Margin),money(d.NPR1),money(d.NPR2)]));
  daily.querySelectorAll('tbody tr').forEach((r,i)=>{if(i+1===e.ExitDay)r.className='exit-day';if(i+1>e.ExitDay)r.className='ghost'});
  box.replaceChildren(daily);
 };
 check.onchange=fill;fill();
 modal('Вход '+date(e.Date)+' · '+conf.Horizon+' торг. дн.',card,legs,
 hint('Безубыток по каждой позиции учитывает фандинг до выхода. Плюс в его вкладе означает поступление. Комиссии исключены.'),lab,box);
}

// SVG strips preserve calendar order for trades and the actual spacing of
// the cash thresholds in the risk curve. Hover reads the original value.
function strip(points,read,activate,step=false){
 const wrap=el('div'),caption=el('div',undefined,'readout');
 const svg=document.createElementNS('http://www.w3.org/2000/svg','svg');
 svg.setAttribute('class','chart-area');svg.setAttribute('role','img');
 svg.setAttribute('aria-label',step?'Доля входов с НПР2 ниже нуля в зависимости от капитала':'Результат по датам входа');
 wrap.append(svg,caption);
 const add=(tag,attrs,t)=>{
  const x=document.createElementNS(svg.namespaceURI,tag);
  for(const [k,v]of Object.entries(attrs))x.setAttribute(k,v);
  if(t!==undefined)x.textContent=t;svg.append(x);return x;
 };
 const draw=()=>{
  if(!svg.isConnected||!svg.clientWidth)return;
  svg.replaceChildren();
  const w=svg.clientWidth,h=svg.clientHeight,r=w-14,l=76,t=14,b=h-26;
  const min=Math.min(0,...points.map(p=>p.y)),max=Math.max(0,...points.map(p=>p.y))||1;
  const x=v=>l+(v-points[0].x)/(points.at(-1).x-points[0].x||1)*(r-l);
  const y=v=>b-(v-min)/(max-min)*(b-t);
  const label=(x,y,s,a)=>add('text',{x,y,fill:'#566b88','font-size':11,'text-anchor':a},s);
  for(let i=0;i<5;i++){
   const v=min+(max-min)*i/4;
   add('line',{x1:l,x2:r,y1:y(v),y2:y(v),stroke:'#e2e8f4'});
   label(l-7,y(v)+4,step?fmt(+v.toFixed(2))+'%':compact(v/100),'end');
  }
  add('line',{x1:l,x2:r,y1:y(0),y2:y(0),stroke:'#99abc5'});
  const color=step?'#c9542b':'#255be4';
  const d=points.map((p,i)=>(!i?'M':step?'H':'L')+x(p.x)+(i&&step?'V':' ')+y(p.y)).join(' ');
  add('path',{d,stroke:color,fill:'none','stroke-width':step?2.4:1.55,'stroke-linejoin':'round'});
  label(l,b+20,points[0].label,'start');
  if(points.length>1)label(r,b+20,points.at(-1).label,'end');
  const dot=add('circle',{fill:color,r:4.5,stroke:'#fff','stroke-width':1.5});
  const mark=i=>{dot.setAttribute('cx',x(points[i].x));dot.setAttribute('cy',y(points[i].y));caption.textContent=read(i)};
  const idx=e=>{
   const px=e.clientX-svg.getBoundingClientRect().left;
   const i=points.findIndex(p=>x(p.x)>=px);
   if(i<0)return points.length-1;
   if(!i)return 0;
   return x(points[i].x)>px&&(step||x(points[i].x)-px>px-x(points[i-1].x))?i-1:i;
  };
  svg.onpointermove=e=>mark(idx(e));svg.onclick=e=>activate(idx(e));
  mark(points.length-1);
 };
 const ob=new ResizeObserver(()=>{if(!svg.isConnected)ob.disconnect();else draw()});ob.observe(svg);
 return wrap;
}
function compact(n){return n.toLocaleString('ru-RU',{notation:'compact',maximumFractionDigits:1})}
function bars(values,orange=false){
 const rows=el('div'),peak=Math.max(1,...values.map(x=>x[1]));
 for(const [label,n] of values){
  const row=el('div',label,'bar-row'+(orange?' orange':''));
  const box=el('span'),ink=el('i');ink.style.width=n/peak*100+'%';box.append(ink);
  row.append(box,el('b',fmt(n)));rows.append(row);
 }
 return rows;
}
function showTrades(){
 const dst=$('extra'),s=result.Stats,entries=result.Entries;
 const nav=menu([['profit','Финрезультат'],['funding','Фандинг'],['timing','До НПР2 < 0']],part,id=>{
  part=id;tradePage=0;tradeFilter=id==='timing'?'hit':'all';tradeSort={key:'Date',dir:-1};showTrades();
 });
 dst.replaceChildren(nav);
 if(part==='timing'){
  if(!s.Events){dst.append(block(title('Нарушений НПР2 не было'),hint('За выбранный срок проверено входов — '+fmt(entries.length)+'.')));return}
  dst.append(kpis(['Средний срок',fmt(+s.MeanDays.toFixed(2))+' дн.',fmt(s.Events)+' входов с нарушением'],['Медиана',fmt(s.MedianDays)+' дн.','Торговые сессии'],['Самый быстрый',fmt(s.Fastest)+' дн.',fmt(s.Unique)+' уникальных дат нарушения']));
  const area=el('div',undefined,'subgrid');
  area.append(block(title('День первого нарушения'),bars(s.Distribution.map(p=>[p.From===p.To?''+p.From:p.From+'–'+p.To,p.Count]),true)),
   block(title('Даты с наибольшим числом нарушений'),bars(s.Clusters.slice(0,8).map(c=>[date(c.Date),c.Count])),hint('Соседние входы могут реагировать на одно движение рынка. Учитываем только первое нарушение каждого входа.')));
  dst.append(area);
 }else{
  const carry=part==='funding';
  if(carry)dst.append(kpis(['Средний расход',rub(s.AvgFunding),percent(s.AvgCarryPct)+' от капитала'],['В годовом выражении',percent(s.AvgAnnual),'Среднее по сделкам · 365 дней'],['Из прибыли в убыток',fmt(s.Eroded),pct(s.Eroded,entries.length)+' всех входов']));
  else dst.append(kpis(['Средний результат',rub(s.Mean),percent(s.MeanReturn)+' в среднем',pnlColor(s.Mean)],['Медиана',rub(s.Median),fmt(entries.length)+' входов'],['Прибыльные',pct(s.Wins,entries.length),fmt(s.Wins)+' из '+fmt(entries.length)]));
  const value=e=>carry?e.Funding:e.PnL;
  dst.append(block(title(carry?'Расход на фандинг по датам входа, ₽':'Результат по датам входа, ₽'),
   strip(entries.map((e,i)=>({x:i,y:value(e),label:date(e.Date)})),i=>date(entries[i].Date)+' → '+date(entries[i].Exit)+'  ·  '+rub(value(entries[i]))+'  ·  '+(entries[i].Hit2?'НПР2 < 0':'Конец срока'),i=>journal(entries[i])),
   hint(carry?'Плюс — расход, минус — поступление. Стоимость за год равна доле расхода в капитале × 365 / календарные дни до выхода.':'Выход на первом НПР2 < 0 или в конце срока. Цена выхода расчётная. Включён фандинг, комиссии исключены. Нажмите точку для проверки.'),
   ...(carry?[pair('Среднее движение для оплаты фандинга',percent(s.AvgBreakEven)+' от номинала'),pair('Средний результат от цены',rub(s.AvgMove)),pair('После фандинга',rub(s.Mean))]:
     [pair('Худший результат',rub(s.Worst)),pair('Средний результат при НПР2 < 0',s.Events?rub(s.MeanEvent):'—')])));
 }
 const list=block();dst.append(list);
 const filters={all:()=>true,hit:e=>e.Hit2,profit:e=>e.PnL>0,loss:e=>e.PnL<0,eroded:e=>e.Move>0&&e.PnL<0};
 const render=()=>{
  const select=options([['all','Все входы'],['hit','НПР2 < 0'],['profit','Прибыль'],['loss','Убыток'],['eroded','Убыток из-за фандинга']],tradeFilter,v=>{tradeFilter=v;tradePage=0;render()},'Фильтр сделок');
  const items=sortRows(entries.filter(filters[tradeFilter]),tradeSort);
  const pages=Math.ceil(items.length/25);tradePage=Math.max(0,Math.min(pages-1,tradePage));
  list.replaceChildren(line(title('Сделки · '+fmt(items.length)),select));
  if(!items.length){list.append(hint('Таких входов нет.'));return}
  const cols=part==='funding'?[['Date','Вход'],['ExitDay','Дни'],['Funding','Расход, ₽'],['CarryPct','От взноса'],['AnnualCarry','Годовые'],['BreakEvenPct','От номинала'],['PnL','Итог, ₽']]:
   [['Date','Вход'],['Exit','Выход'],['ExitDay','Дни'],['Hit2','Причина'],['Move','Цена Δ, ₽'],['Funding','Расход, ₽'],['PnL','Итог, ₽'],['Return','Доходность']];
  const sc=grid(cols.map(c=>c[1]),items.slice(25*tradePage,25*tradePage+25).map(e=>cols.map(([k])=>{
   if(k==='Date')return button(date(e.Date),()=>journal(e),'link');
   if(k==='Exit')return date(e.Exit);
   if(k==='ExitDay')return e.ExitDay;
   if(k==='Hit2')return e.Hit2?'НПР2 < 0':'Срок';
   if(['Move','Funding','PnL'].includes(k))return money(e[k]);
   return percent(e[k]);
  })));
  sc.querySelectorAll('th').forEach((th,i)=>{
   const [key,name]=cols[i],on=tradeSort.key===key;
   th.style.padding='0';
   if(on)th.setAttribute('aria-sort',tradeSort.dir===1?'ascending':'descending');
   th.replaceChildren(button(name+(on?(tradeSort.dir===1?' ↑':' ↓'):' ↕'),()=>{tradeSort={key,dir:on?-tradeSort.dir:1};tradePage=0;render()},'sort'));
  });
  list.append(sc);
  if(pages>1){
   const prev=button('← Назад',()=>{tradePage--;render()}),next=button('Далее →',()=>{tradePage++;render()});
   prev.disabled=!tradePage;next.disabled=tradePage===pages-1;
   const pager=line(prev,el('span',(tradePage+1)+' / '+pages),next);pager.classList.add('pager');list.append(pager);
  }
 };
 render();
}

function showPlan(id){
 const dst=$('extra'),c=configUsed;
 const fields=el('div',undefined,'inputgrid'),ans=el('div');
 const budget=planBudget??(c.Cash?c.Cash/100:100000);
 let amount=budget;
 fields.append(numeric('Допустимая доля НПР2 < 0, %',planTarget,0,100,0.01,v=>{planTarget=v;schedule()}),
  numeric('Бюджет для подбора объёма, ₽',amount,0.01,statusInfo.MaxCash/100,0.01,v=>{amount=v;planBudget=v;schedule()}));
 dst.append(block(title('Сколько средств нужно для выбранных позиций'),fields,hint('Срок и состав берутся из модели слева. Для всех дат с полными данными должно хватать денег на вход. Бюджет используется только для подбора объёма.')),ans);
 let version=0,wait;
 function schedule(){
  const rev=++version;
  clearTimeout(wait);
  ans.replaceChildren(hint('Вычисляем порог для каждой даты…'));
  wait=setTimeout(async()=>{
   try{
    if(!(amount>0&&amount<=statusInfo.MaxCash/100&&planTarget>=0&&planTarget<=100)||![amount,planTarget].every(x=>Math.abs(x*100-Math.round(x*100))<Math.max(0.0001,x*100*Number.EPSILON)))throw Error('Введите бюджет и целевую долю с точностью до двух знаков.');
    const p=await api.Size(c,Math.round(planTarget*100),Math.round(amount*100));
    if(id!==extraId||rev!==version)return;
    const names=p.MaxPositions.map(l=>l.Code+' × '+fmt(l.Lots)).join('  ·  ');
    const chooseCash=k=>{cfg.mode='rub';cfg.rub=k/100;goSection('overview');controls()};

    const first=block(title('Доля НПР2 < 0 при разном капитале'),
      strip(p.Levels.map(d=>({x:d.Cash,y:100*d.Hits/p.Base,label:compact(d.Cash/100)+' ₽'})),i=>rub(p.Levels[i].Cash)+' · '+fmt(p.Levels[i].Hits)+' из '+fmt(p.Base)+' · '+pct(p.Levels[i].Hits,p.Base),i=>{},true),
      hint('Ступени показывают точные пороги в рублях. Равенство НПР2 нулю допустимо. Пропущено периодов с неполными данными — '+fmt(p.Missing)+'.'));
    const k=button('Подставить капитал в модель',()=>chooseCash(p.Capital),'primary inline-action');k.disabled=p.Capital>statusInfo.MaxCash;first.append(k);
    const lots=block(title('Максимальный объём при бюджете '+rub(p.Budget)),hint(p.MaxPositions[0].Lots?names:'Бюджета недостаточно даже для одного минимального набора.'),hint('Сохраняются направления и пропорции контрактов. Предел программы — '+fmt(statusInfo.MaxLots)+' на инструмент. Учитывайте ограничения модели MR1.'));
    if(p.MaxPositions[0].Lots)lots.append(button('Подставить объём и бюджет',()=>{
     cfg.positions.forEach((v,i)=>v.lots=Math.abs(p.MaxPositions[i].Lots));chooseCash(p.Budget);
    },'link'));
    ans.replaceChildren(kpis(['Минимум для цели',rub(p.Capital),'На исходный портфель'],['Частота при этой сумме',pct(p.Hits,p.Base),fmt(p.Hits)+' из '+fmt(p.Base)],['Только на вход',rub(p.Floor),'Максимум стартового ГО']),first,lots);
   }catch(e){if(id===extraId&&rev===version)ans.replaceChildren(el('div',explain(e),'warn-card'))}
  },160);
 }
 schedule();
}

function accountCards(a){
 return kpis(['Средства',rub(a.Equity),'ГО '+rub(a.Margin)],['НПР1',rub(a.NPR1),'До нормы '+rub(a.ToInitial),pnlColor(a.NPR1)],['НПР2',rub(a.NPR2),'До нормы '+rub(a.ToMinimum),pnlColor(a.NPR2)]);
}
function deltaRows(z){
 const a=z.Now,b=z.Then;
 return grid(['Показатель, ₽','До','После','Изменение'],[['Equity','Средства'],['Move','От изменения цен'],['Funding','Расход на фандинг'],['PnL','Результат'],['Margin','ГО'],['NPR1','НПР1'],['NPR2','НПР2'],['ToMinimum','Довнести до НПР2 = 0']].map(([k,name])=>[name,money(a[k]),money(b[k]),money(b[k]-a[k])]));
}
function stressPanel(container,book,quotes,initial){
 const form=el('div'),gridBox=el('div',undefined,'inputgrid'),output=el('div');
 let days=1,mult=1,token=0,timer;
 const changes=initial.Legs.map(l=>({code:l.Code,move:0,rate:l.Rate/10000}));
 function inputs(){
  form.replaceChildren();gridBox.replaceChildren();
  changes.forEach((c,i)=>{
   const row=el('div',undefined,'scenario');
   row.append(el('b',c.code+' × '+fmt(initial.Legs[i].Lots)),numeric('Изменение цены, %',c.move,-99.99,1000,0.01,v=>{c.move=v;run()}),
     numeric('Новая ставка ГО, %',c.rate,0.0001,500,0.0001,v=>{c.rate=v;run()}));
   form.append(row);
  });
  gridBox.append(numeric('Множитель фандинга',mult,0,10,0.01,v=>{mult=v;run()}),numeric('Доп. сессии фандинга',days,0,250,1,v=>{days=v;run()}));
 }
 const reset=button('Вернуть исходные',()=>{days=0;mult=1;changes.forEach((x,i)=>{x.move=0;x.rate=initial.Legs[i].Rate/10000});inputs();run()},'link');
 function run(){
  const key=++token;
  clearTimeout(timer);
  output.replaceChildren(hint('Пересчитываем…'));
  timer=setTimeout(async()=>{
   try{
    if(!Number.isInteger(days)||days<0||days>250||!(mult>=0&&mult<=10))throw Error('Проверьте срок и множитель фандинга.');
    const shocks=changes.map(x=>{
     if(!(x.move>-100&&x.move<=1000&&x.rate>=0.0001&&x.rate<=500))throw Error('Проверьте сдвиги цен и ставки ГО.');
     return {Code:x.code,PriceBP:Math.round(x.move*100),RatePPM:Math.round(x.rate*10000),FundingBP:Math.round(mult*10000),Days:days};
    });
    const z=await api.Value(book,quotes,shocks);
    if(key!==token||!container.isConnected)return;
    output.replaceChildren(accountCards(z.Then),block(title('Влияние на портфель'),deltaRows(z),
     grid(['Контракт','Цена до','Цена после','ГО после, ₽','Итог после, ₽'],z.Legs.map(l=>[l.Code,price(l.Price),price(l.ShockPrice),money(l.ShockMargin),money(l.ShockPnL)]))));
   }catch(e){if(key===token)output.replaceChildren(el('div',explain(e),'warn-card'))}
  },130);
 }
 inputs();
 container.replaceChildren(block(line(title('Сценарий на '+date(initial.Date)),reset),form,gridBox,
  hint('Цены меняются одновременно. Капитал '+rub(initial.Now.Cash)+' фиксирован. На каждую дополнительную сессию берём последний дневной SWAPRATE × множитель. При нуле сессий считаем мгновенный шок.')),output);
 run();
}
async function showStress(){
 const id=extraId,book={Config:configUsed,Open:[]};
 const dst=$('extra'),area=el('div');
 dst.append(hint('Условный вход по последним дневным ценам выбранного периода. Открытые сделки можно проверить во вкладке «Мой портфель».'),area);
 try{
  const z=await api.Value(book,[],[]);
  if(id===extraId)stressPanel(area,book,[],z);
 }catch(e){if(id===extraId)area.replaceChildren(el('div',explain(e),'warn-card'))}
}

const bookKey='moex-risks-open-v1';
let savedBook=null,draft,dirty=false,pricing='fix',markVersion=0,notified=0;
function snapshotFromModel(){
 return {cash:cfg.mode==='rub'?cfg.rub:null,level:cfg.level,legs:cfg.positions.map(p=>({...p,price:null,date:''}))};
}
function needsRates(){return !!savedBook&&savedBook.level!=='FIX'}
function prepareBook(b){
 if(!b||!(b.cash>=0.01&&b.cash<=statusInfo.MaxCash/100))throw Error('Укажите внесённый капитал в рублях.');
 if(Math.abs(Math.round(b.cash*100)-b.cash*100)>Math.max(.0001,b.cash*100*Number.EPSILON))throw Error('Укажите капитал с точностью до копейки.');
 const positions=[],open=[];
 for(const p of b.legs){
  if(!codes.includes(p.code)||![1,-1].includes(p.dir)||!Number.isInteger(p.lots)||p.lots<1||p.lots>statusInfo.MaxLots||!(p.price>0&&p.price<=1000)||!p.date||p.date<'2022-12-05')throw Error('Проверьте количество, цену и торговую дату каждой позиции.');
  if(b.level==='FIX'&&!(p.rate>=0.0001&&p.rate<=100))throw Error('Укажите ручные ставки ГО до 100%.');
  positions.push({Code:p.code,Lots:p.lots*p.dir,PPM:Math.round(p.rate*10000)});
  open.push({Code:p.code,Date:p.date,Price:Math.round(p.price*100000)});
 }
 return {Config:{Positions:positions,Cash:Math.round(b.cash*100),DepositBP:0,Level:b.level,Horizon:1,Max:1,Common:false,From:'',To:''},Open:open};
}
function initBook(){
 try{
  const v=JSON.parse(localStorage.getItem(bookKey));
  if(v?.legs?.length&&v.legs.every(p=>codes.includes(p.code))){prepareBook(v);savedBook=v}
  $('auto').checked=!!savedBook&&localStorage.getItem(bookKey+'-auto')==='1';
  $('notify').checked=localStorage.getItem(bookKey+'-notify')==='1';
 }catch{}
 draft=savedBook?structuredClone(savedBook):snapshotFromModel();
 if($('auto').checked)pricing='last';
 $('realLevel').replaceChildren(...Array.from($('level').options,x=>new Option(x.text,x.value)));
 $('realLevel').onchange=e=>{draft.level=e.target.value;changeBook();drawBook()};
 $('realCash').oninput=e=>{draft.cash=e.target.valueAsNumber;changeBook()};
 $('addReal').onclick=()=>{
  const code=codes.find(x=>!draft.legs.some(p=>p.code===x));
  if(code){draft.legs.push({code,dir:1,lots:1,rate:defaults[code],price:null,date:''});changeBook();drawBook()}
 };
 $('copyBook').onclick=()=>{draft=snapshotFromModel();changeBook();drawBook()};
 $('clearBook').onclick=()=>modal('Удалить сохранённый портфель?',
  hint('Позиции и параметры уведомлений будут удалены с этого компьютера. История котировок, ставки и настройки модели сохранятся.'),
  line(button('Отмена',()=>$('modal').close()),button('Удалить портфель',()=>{
   try{
    for(const suffix of ['-auto','-notify',''])localStorage.removeItem(bookKey+suffix);
    markVersion++;savedBook=null;draft=snapshotFromModel();dirty=false;notified=0;pricing='fix';
    $('auto').checked=$('notify').checked=false;$('warning').hidden=true;
    $('modal').close();drawBook();renderBook();
   }catch(e){$('modal').close();bookMsg(explain(e))}
  },'primary')));
 $('undoReal').onclick=()=>{dirty=false;draft=savedBook?structuredClone(savedBook):snapshotFromModel();drawBook();renderBook()};
 $('saveReal').onclick=()=>{
  try{
   prepareBook(draft);
   localStorage.setItem(bookKey,JSON.stringify(draft));savedBook=structuredClone(draft);
   dirty=false;notified=0;drawBook();renderBook();
  }catch(e){bookMsg(explain(e))}
 };
 tabHandler('pricing',id=>{pricing=id;renderBook()});
 $('tick').onclick=()=>{pricing='last';renderBook()};
 $('notify').onchange=()=>{try{localStorage.setItem(bookKey+'-notify',$('notify').checked?'1':'0')}catch{}notified=0};
 $('auto').onchange=()=>{
  if(!savedBook||dirty){$('auto').checked=false;bookMsg('Сначала сохраните состав портфеля.');return}
  try{localStorage.setItem(bookKey+'-auto',$('auto').checked?'1':'0')}catch{}
  if($('auto').checked){pricing='last';renderBook()}
 };
 setInterval(()=>{
  if(!busy&&savedBook&&!dirty&&$('auto').checked&&!$('tick').disabled){
   pricing='last';
   // Once the Moscow date changes, fetch daily bars before the next LAST.
   const through=new Date(Date.now()+(3-24)*3600000).toISOString().slice(0,10);
   if(statusInfo.Until<through)sync('quotes');else renderBook();
  }
 },300000);
 drawBook();
}
function bookMsg(msg){$('bookMessage').textContent=msg;$('bookMessage').hidden=!msg}
function changeBook(){
 dirty=true;markVersion++;$('valuation').replaceChildren();$('tick').disabled=false;
 $('warning').hidden=true;
 $('markStamp').textContent='Редактирование';$('savedStatus').textContent='Изменения не сохранены';
 $('undoReal').disabled=false;bookMsg('Сохраните изменения для пересчёта. Автообновление приостановлено.');
}
function drawBook(){
 $('clearBook').hidden=!savedBook;
 $('realCash').value=draft.cash??'';$('realLevel').value=draft.level;
 $('undoReal').disabled=!dirty;
 $('savedStatus').textContent=dirty?'Изменения не сохранены':savedBook?'Сохранено на этом компьютере':'Введите параметры фактических сделок';
 const host=$('realRows');host.replaceChildren();
 $('addReal').hidden=draft.legs.length>=codes.length;
 draft.legs.forEach((p,i)=>{
  const choices=codes.filter(x=>!draft.legs.some(q=>q!==p&&q.code===x));
  const select=options(choices.map(x=>[x,x]),p.code,v=>{p.code=v;p.rate=defaults[v];p.price=null;changeBook();drawBook()},'Инструмент');
  const dir=options([['1','Лонг'],['-1','Шорт']],String(p.dir),v=>{p.dir=+v;dir.classList.toggle('short',p.dir<0);changeBook()},'Направление');
  dir.className='direction'+(p.dir<0?' short':'');
  const top=line(select,dir);
  if(draft.legs.length>1)top.append(button('×',()=>{draft.legs.splice(i,1);changeBook();drawBook()},'close'));
  const box=el('div',undefined,'position'),row=el('div',undefined,'pair');
  row.append(numeric('Контракты',p.lots,1,statusInfo.MaxLots,1,v=>{p.lots=v;changeBook()}),numeric('Цена входа',p.price??'',0.00001,1000,0.00001,v=>{p.price=v;changeBook()}));
  const lab=el('label','Дата входа'),dt=el('input');dt.type='date';dt.min='2022-12-05';dt.value=p.date;dt.onchange=()=>{p.date=dt.value;changeBook()};lab.append(dt);
  box.append(top,row,lab);
  if(draft.level==='FIX')box.append(numeric('Ставка ГО, %',p.rate,0.0001,100,0.0001,v=>{p.rate=v;changeBook()}));
  host.append(box);
 });
}
function refreshBookAfterSync(){
 if(section==='book'||savedBook&&$('auto').checked)renderBook()
}
async function renderBook(){
 if(dirty)return;
 const dst=$('valuation'),token=++markVersion;
 tabs('pricing',pricing);bookMsg('');dst.replaceChildren();$('tick').disabled=false;
 if(!savedBook){$('markStamp').textContent='Нет сохранённых позиций';dst.append(block(title('Добавьте первую позицию'),hint('Заполните цену и дату входа, количество и общий капитал слева. «Из модели» копирует инструменты и направления. Для проверки дневных итогов нужны загруженные сессии с даты открытия.')));return}
 const live=pricing==='last';
 $('markStamp').textContent=live?'Запрашиваем LAST и дату сделки…':'Пересчёт по сохранённой истории…';
 $('tick').disabled=true;
 try{
  const book=prepareBook(savedBook);
  const quotes=live?await api.Latest(savedBook.legs.map(l=>l.code),savedBook.level):[];
  if(token!==markVersion)return;
  const z=await api.Value(book,quotes,[]);
  if(token!==markVersion)return;
  const a=z.Now;
  $('markStamp').textContent=(live?'Последняя сделка · ':'Расчётная цена · ')+date(z.Date)+(z.FundedUntil?' · Фандинг по '+date(z.FundedUntil):' · Нет дневной истории');
  const warning=!z.FundedUntil?'В день открытия начислений нет. ':z.FundedUntil<statusInfo.Until?'История заканчивается раньше вчерашней даты. Проверьте календарь и обновление. ':'';
  const cutoff=z.FundedUntil&&z.FundedUntil<z.Date?'Начисления после '+date(z.FundedUntil)+' не включены. ':'';
  bookMsg(warning+(live?cutoff+'Котировки могут запаздывать. Время сделок московское.':''));
  dst.append(accountCards(a),block(title('Результат с момента открытия'),
   pair('Изменение цены',rub(a.Move)),pair('Вклад фандинга',rub(-a.Funding)),pair('Итого без комиссий',rub(a.PnL)+' · '+percent(a.Return)),
   grid(['Инструмент','Кол-во','Открытие','Цена входа',live?'LAST':'Расчётная','Итог, ₽',...(live?['Время МСК']:[])],z.Legs.map(l=>[l.Code,l.Lots,date(l.Date),price(l.Entry),price(l.Price),money(l.PnL),...(live?[l.TradeTime]:[])]))),
   block(title('Запас до нарушения'),
    grid(['Контракт','ГО, %','ГО, ₽','Расход, ₽','Безубыток','Цена НПР2 ≈ 0'],z.Legs.map(l=>[l.Code,fmt(l.Rate/10000),money(l.Margin),money(l.Funding),price(l.BreakEven),l.Critical>0?(l.CriticalUp?'↑ ':'↓ ')+price(l.Critical):'—'])),
    hint('Порог для каждой позиции рассчитан при неизменных остальных ценах, ставках и фандинге. Стрелка показывает опасное направление. Прочерк означает отсутствие положительного порога. Суммы «До нормы» — пополнение для достижения нуля.')));
  const area=el('div'),toggle=fold('Стресс-тест открытых позиций',area);
  toggle.ontoggle=()=>{if(toggle.open&&!area.childElementCount)stressPanel(area,book,quotes,z)};
  dst.append(toggle);
  const level=a.NPR2<0?2:a.NPR1<0?1:0;
  $('warning').textContent=level?'Мой портфель · '+date(z.Date)+' · расчётный НПР'+level+' ниже нуля. Проверьте счёт у брокера.':'';
  $('warning').hidden=!level;
  if($('notify').checked&&level>notified)api.Alert(level).catch(()=>bookMsg('Windows не приняла уведомление. Проверьте предупреждение в приложении.'));
  notified=level;
 }catch(e){
  if(token!==markVersion)return;
  $('markStamp').textContent='Оценка недоступна';
  bookMsg(explain(e)+(live?' Можно выбрать «По итогам дня» для отдельной оценки.':' Проверьте наличие истории и ставок.'));
  $('warning').hidden=!$('auto').checked;
  $('warning').textContent='Мой портфель · не удалось обновить оценку. Проверьте данные.';
  if(savedBook.level!=='FIX')dst.append(button('Загрузить ставки последнего дня',()=>sync('bookRates'),'link'));
 }finally{if(token===markVersion)$('tick').disabled=false}
}
