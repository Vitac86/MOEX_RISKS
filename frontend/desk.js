'use strict';
// The table holds the whole RFUD snapshot. Only the visible page creates DOM rows.
const REFRESH_MS=60000, PAGE_SIZE=14, HISTORY_TTL=30*60000;
const idOf=code=>'forts/RFUD/'+code;
const moscowDay=()=>new Date(Date.now()+10800000).toISOString().slice(0,10);
const stampRu=t=>t?new Date(t).toLocaleString('ru-RU',{timeZone:'Europe/Moscow',day:'2-digit',month:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit'}):'—';
const quote=v=>v==null?'—':v.toLocaleString('ru-RU',{maximumFractionDigits:8});
const cashRu=v=>v==null?'—':v.toLocaleString('ru-RU',{minimumFractionDigits:2,maximumFractionDigits:2})+' ₽';
const signed=v=>v==null?'—':(v>0?'+':'')+percent(v);
const exp=l=>!l.Expiry?'—':l.Expiry>='2099-01-01'?'Вечный':date(l.Expiry);
const typeOf=l=>l.Expiry>='2099-01-01'?'perp':l.Expiry?'term':!l.Asset||l.Code.endsWith('_CLT')?'other':'unknown';
const toned=(n,text)=>el('span',text,n>0?'plus':n<0?'minus':'');
let area='market',segment='all',pageIndex=0,sortBy='Volume',ascending=false;
let snapshot={},marketStamp='',listings=[],byKey=new Map(),selected='',typed='',polling=false,problem='',lastPoll='',nextPoll='',failures=0;
let register={Version:0,Operations:[],Stars:[],Cash:0},inventory={Rows:[]},held=new Set(),logMode='open',lockWrite=false;
let metric='Price',daysBack=90,trendKey='',trend=null,chartVersion=0,trendDue=0,markSeq=0;
function selectArea(id){
 area=id;tabs('areas',id);paintStatus();
 for(const k of ['market','ledger','research'])$(k+'Page').hidden=k!==id;
 if(id==='research'){renderSection();if(section==='book')renderBook();requestAnimationFrame(plot)}
 if(id==='ledger')drawLedger();
 if(id==='market'){drawMarket();loadChart()}
}
function nextCheck(){
 return polling?'Проверяем ISS…':nextPoll?stampRu(nextPoll).slice(-8)+' МСК':'при запуске';
}
function sourceStatus(){
 const box=el('div');box.id='marketSource';
 const label=snapshot.Archive?'Архив итогов торгов':snapshot.Received?'Таблица текущей сессии':'Ожидание данных';
 box.append(pair('Источник','iss.moex.com · FORTS / RFUD'),pair('Данные на экране',label),
  pair('Торговая дата',date(snapshot.Day)),pair('Время данных ISS, МСК',marketStamp||'—'),
  pair('Последнее успешное обновление рынка, МСК',stampRu(snapshot.Received)),
  pair('Последняя проверка, МСК',stampRu(lastPoll)),pair('Следующая проверка',nextCheck()));
 if(problem)box.append(hint('Последний запрос · '+problem));
 if(listings.length){
  const count=fn=>fmt(listings.filter(fn).length);
  const counts=el('div',undefined,'market-counts');
  const cell=(label,v)=>{const a=el('div');a.append(el('small',label),el('b',v));return a};
  counts.append(cell('Кодов RFUD',fmt(listings.length)),cell('С ценой',count(l=>l.Price!=null)),
   cell('С размером лота',count(l=>l.Lot>0)),cell('С шагом и стоимостью',count(l=>l.Tick>0&&l.Step>0)),cell('С ГО',count(l=>l.Margin>0)));
  box.append(counts,hint(snapshot.Archive?
   'У архивных итогов другой состав кодов. В них нет спецификаций и ГО. Дневная история графиков обновляется отдельно.':
   'Счётчики относятся к показанному снимку. Цена учитывает последнюю сделку или расчётную цену. Отдельные поля могут отсутствовать у части кодов.'));
 }
 return box;
}
function refreshSources(){
 if($('modal').open&&$('marketSource'))sources();
}
function deskHelp(){
 modal('Как читать рынок и портфель',
  title('Источник и цена'),hint('Коды и значения берутся из ISS Московской биржи. В колонке цены указан источник — последняя сделка LAST либо расчётная цена SETTLEPRICE. Изменение LAST измеряется к цене последней сделки предыдущего дня, расчётной цены — к предыдущей расчётной цене. Нулевое значение фандинга отличается от пропуска.'),
  title('Как записывать сделки'),hint('Одна строка в журнале — одна покупка или продажа. Внутри дня важен порядок ввода. Сделка в сторону позиции меняет среднюю цену. Встречная сделка сокращает позицию, закрывает её либо открывает остаток в противоположную сторону. Исполнение и перенос на другую серию вносятся вручную.'),
  title('Что входит в оценку'),hint('Движение цены в рублях = (цена оценки − средняя цена входа) × контракты со знаком × STEPPRICE / MINSTEP. Закрытая часть рассчитана по цене встречной сделки с тем же текущим множителем. Исторический курс мог отличаться. Фандинг вечных контрактов и доступные дивидендные поправки показаны отдельно по ежедневному остатку до сделок дня. Комиссии и поставка не включены. Если данных хотя бы по одной позиции не хватает, общий показатель скрыт.'),
  title('Обеспечение'),hint('Справочная сумма равна INITIALMARGIN × модуль количества контрактов по каждой позиции. Концентрация, сторона сделки и взаимозачёты в этом показателе не учтены. В журнале НПР оценены по справочному ГО снимка. В разделе «Анализ риска» ставки и даты выбираются отдельно для моделирования. Переносится открытый остаток по каждому коду. Вход моделируется заново на каждую дату.'),
  title('Свежесть данных'),hint('При открытом приложении рынок проверяется автоматически раз в минуту. При ошибках интервал растёт до 15 минут. Бесплатные данные могут запаздывать. Дневная история запрашивается отдельно по вчерашнее число по Москве. Нажмите на статус ISS, чтобы проверить дату данных.'));
}
function paintStatus(){
 const behind=!!marketStamp&&Date.now()-Date.parse(marketStamp.replace(' ','T')+'+03:00')>30*60000;
 const stale=!!problem||snapshot.Archive||!listings.length||snapshot.Day<moscowDay()||behind;
 $('linkDot').classList.toggle('warn',stale);
 const state=!listings.length?(problem?'нет данных':'подключение'):snapshot.Archive?'архив':problem?'сохранённый снимок':marketStamp?marketStamp.slice(-8):date(snapshot.Day);
 $('connection').textContent='ISS · '+state;
 const note=$('syncAlert');
 note.hidden=!stale||area==='research'&&!problem;
 const data=snapshot.Archive?'Показан архив за '+date(snapshot.Day)+' без спецификаций и ГО.':
  !listings.length?'Ожидаем таблицу рынка.':'Показан снимок за '+date(snapshot.Day)+(marketStamp?' на '+marketStamp.slice(-8)+' МСК':'')+'.';
 const event=polling?'Проверяем ISS…':problem?'Следующая попытка в '+nextCheck()+'.':behind?'Время биржевых данных старше 30 минут.':'';
 note.textContent=[data,problem&&!polling?'Обновление не удалось. '+problem:'',event].filter(Boolean).join(' ');
 refreshSources();
}
function applySnapshot(s){
 snapshot=s;listings=s.Items||[];
 marketStamp=listings.reduce((m,l)=>l.Date===s.Day&&l.Stamp>m?l.Stamp:m,'');
 byKey=new Map(listings.map(l=>[l.Key,l]));
 for(const o of $('group').options){
  o.disabled=o.value!=='all'&&!listings.some(l=>typeOf(l)===o.value);
 }
 if($('group').selectedOptions[0]?.disabled)$('group').value='all';
 if(!selected)selected=byKey.has(idOf('USDRUBF'))?idOf('USDRUBF'):listings[0]?.Key||'';
}
async function revalue(){
 const seq=++markSeq;
 try{
  const fresh=await api.Holdings();
  if(seq!==markSeq)return;
  inventory=fresh;inventory.Rows??=[];
  held=new Set(inventory.Rows.filter(h=>h.Lots).map(h=>h.Key));
  $('counter').textContent=held.size||'';
  if(area==='ledger')drawLedger();
  if(area==='market'){drawMarket();loadChart()}
 }catch(e){if(seq===markSeq){$('accountView').replaceChildren(hint(explain(e)));$('holdings').replaceChildren()}}
}
async function poll(){
 if(polling)return;
 polling=true;paintStatus();
 try{
  const data=await api.PollMarket();
  if(!data.Items?.length)throw Error('Пустой список RFUD');
  applySnapshot(data);problem='';failures=0;await getUniverse();await revalue();
  if(cfg.fixedStep&&section!=='stress'&&section!=='book')queue();
  if(area==='market')loadChart();
 }catch(e){problem=explain(e);failures++}
 finally{
  const delay=Math.min(15,2**Math.min(4,Math.max(0,failures-1)))*REFRESH_MS;
  lastPoll=new Date().toISOString();nextPoll=new Date(Date.now()+delay).toISOString();
  polling=false;paintStatus();setTimeout(poll,delay);
 }
}
async function commit(change){
 if(lockWrite)return false;
 lockWrite=true;
 try{
  const r=structuredClone(register);change(r);
  register=await api.SaveRegister(r);register.Operations??=[];register.Stars??=[];
  scheduleSelection();await revalue();
  return true;
 }catch(e){
  if($('modal').open&&$('orderError'))$('orderError').textContent=explain(e);
  else modal('Изменения не сохранены',hint(explain(e)));
  return false
 }finally{lockWrite=false}
}
function toggleStar(k){
 commit(r=>{r.Stars=r.Stars.includes(k)?r.Stars.filter(x=>x!==k):[...r.Stars,k]});
}
function matching(){
 const q=typed.toUpperCase().trim().split(/\s+/);
 const stars=new Set(register.Stars),type=$('group').value;
 let results=listings.filter(l=>{
  if(segment==='stars'&&!stars.has(l.Key)||segment==='held'&&!held.has(l.Key)||type!=='all'&&typeOf(l)!==type)return false;
  const hay=[l.Code,l.Name,l.Asset,l.Title,l.Expiry].join(' ').toUpperCase();
  return q.every(word=>hay.includes(word));
 });
 const exact=typed.toUpperCase().trim();
 results.sort((a,b)=>{
  const match=Number(b.Code.toUpperCase()===exact)-Number(a.Code.toUpperCase()===exact);
  if(match)return match;
  const x=a[sortBy],y=b[sortBy],mx=x==null||x==='',my=y==null||y==='';
  if(mx!==my)return mx?1:-1;
  return (x<y?-1:x>y?1:0)*(ascending?1:-1)||a.Code.localeCompare(b.Code);
 });
 return results;
}
function stack(a,b,cls=''){
 const box=el('div',undefined,'cell '+cls);
 box.append(el('b',a),el('small',b));return box;
}
function markLabel(l){
 if(!l?.Basis)return 'Нет цены';
 return (l.Basis==='LAST'?'Сделка':'Расч.')+' · '+(l.Clock&&l.Date===snapshot.Day?l.Clock:date(l.Date));
}
function drawMarket(focus=false){
 const rows=matching(),n=Math.ceil(rows.length/PAGE_SIZE);
 $('universe').textContent=fmt(listings.length)+' кодов RFUD · '+(snapshot.Day?date(snapshot.Day):'ожидаем ISS')+(snapshot.Archive?' · Архив итогов':problem?' · Сохранённый снимок':' · Автообновление');
 pageIndex=Math.max(0,Math.min(pageIndex,n-1));
 const items=rows.slice(pageIndex*PAGE_SIZE,(pageIndex+1)*PAGE_SIZE);
 if(focus||!rows.some(r=>r.Key===selected))selected=items[0]?.Key||'';
 const cols=[['',''],['Code','Контракт'],['Price','Цена'],['Change','За день'],['Volume','Объём'],['Interest','Откр. поз.'],['Margin','ГО, ₽']];
 const tb=$('board');
 const cells=items.map(l=>{
  const star=register.Stars.includes(l.Key);
  const st=button(star?'★':'☆',e=>{e.stopPropagation();toggleStar(l.Key)},star?'star fixed':'star');
  st.setAttribute('aria-label',(star?'Убрать из избранного ':'В избранное ')+l.Code);
  const code=stack(l.Code,l.Name===l.Code?l.Asset||'RFUD':l.Name,'symbol');
  if(held.has(l.Key))code.classList.add('owned');
  return [st,code,stack(quote(l.Price),markLabel(l)),toned(l.Change,signed(l.Change)),quote(l.Volume),quote(l.Interest),quote(l.Margin)];
 });
 table(tb,cols.map(c=>c[1]),cells);
 tb.querySelectorAll('th').forEach((th,i)=>{
  if(!i)return;
  const [k,label]=cols[i],on=sortBy===k;
  if(on)th.setAttribute('aria-sort',ascending?'ascending':'descending');
  th.replaceChildren(button(label+(on?ascending?' ↑':' ↓':''),()=>{
    ascending=on?!ascending:k==='Code';sortBy=k;pageIndex=0;drawMarket(true);loadChart();
  },'sort'));
 });
 tb.querySelectorAll('tbody tr').forEach((tr,i)=>{
  const l=items[i];tr.classList.toggle('current',l.Key===selected);
  tr.tabIndex=0;
  tr.onclick=()=>{selected=l.Key;drawMarket();loadChart()};
  tr.onkeydown=e=>{if(e.key==='Enter'&&e.target===tr)tr.click()};
 });
 const next=button('Далее →',()=>{pageIndex++;drawMarket(true);loadChart()}),prev=button('← Назад',()=>{pageIndex--;drawMarket(true);loadChart()});
 next.disabled=pageIndex+1>=n;prev.disabled=!pageIndex;
 const pages=$('marketsPages');
 pages.replaceChildren(el('span',rows.length?'Найдено '+fmt(rows.length):listings.length?'Нет подходящих инструментов':'Ожидаем данные ISS','muted'));
 if(n>1)pages.append(line(prev,el('small',(pageIndex+1)+' / '+n),next));
 instrument(rows.length?byKey.get(selected):null);
}
function instrument(l){
 const box=$('instrument');box.replaceChildren();
 if(!l){box.append(title('Карточка инструмента'),hint('Выберите контракт в таблице. Для поиска подойдёт код или часть названия.'));return}
 const head=el('div');
 head.append(el('h2',l.Code),el('small',l.Title||l.Name));
 const add=button('＋ Сделка',()=>order(l.Key),'primary');
 box.append(line(head,add),line(el('strong',quote(l.Price),'headline'),toned(l.Change,signed(l.Change))),
  el('small',markLabel(l)+(l.Clock?' · '+date(l.Date):'')));
 if(available(l.Code))box.append(button('Анализ риска →',()=>modelFrom([freshLeg(l.Code)],0),'link to-analysis'));
 else box.append(hint(directory.get(l.Code)?.Issue||'Для расчёта нужны параметры серии из ISS.'));
 const target=el('div');target.id='trendBox';
 const field=options([['Price','Расчётная цена'],['Funding','Фандинг'],['Volume','Объём'],['Interest','Откр. позиции']],metric,v=>{metric=v;paintTrend()},'График по дням');
 field.id='metric';
 const periods=menu([['30','1М'],['90','3М'],['365','1Г']],String(daysBack),v=>{daysBack=+v;instrument(l)});
 box.append(line(field,periods),target,
   pair('Базовый актив',l.Asset||'—'),pair('Расчётная цена',quote(l.Settlement)),pair('Последний день торгов',exp(l)),pair('Объём лота',quote(l.Lot)),pair('Шаг цены',quote(l.Step)),pair('Стоимость шага',cashRu(l.Tick)),pair('ГО на контракт',cashRu(l.Margin)),pair('Фандинг · SWAPRATE',quote(l.Funding)),
   pair('Открытые позиции',quote(l.Interest)),pair('Объём за день',quote(l.Volume)));
 if(l.IMTime)box.append(hint('Данные ГО на '+l.IMTime+' МСК'));
 if(snapshot.Archive)box.append(hint('Показан архив. Лот, шаг цены и ГО появятся после получения этих полей из таблицы текущей сессии. График использует отдельную дневную историю.'));
 else if(!l.Lot||!l.Step||!l.Tick||!l.Margin)box.append(hint('Для этой серии ISS передала не все параметры. Прочерк означает отсутствие значения в снимке.'));
 paintTrend();
}
function paintTrend(){
 const dst=$('trendBox');if(!dst)return;
 dst.replaceChildren();
 if(trendKey!==selected||!trend){dst.append(hint('Запрашиваем дневные данные…'));return}
 const all=trend.Rows||[],last=all.at(-1)?.Day;
 const from=last?new Date(Date.parse(last)-daysBack*86400000).toISOString().slice(0,10):'';
 const series=all.filter(b=>b.Day>=from);
 const rows=series.map((b,i)=>({...b,ix:i,value:b[metric]})).filter(b=>b.value!=null);
 if(rows.length<2){
  dst.append(hint(trend.Warning||'Недостаточно дневных данных для графика.'));
  return;
 }
 const min=Math.min(...rows.map(b=>b.value)),max=Math.max(...rows.map(b=>b.value));
 const wrap=el('div',undefined,'trend-chart'),info=el('small'),svg=document.createElementNS('http://www.w3.org/2000/svg','svg');
 svg.setAttribute('viewBox','0 0 320 106');svg.setAttribute('role','img');svg.setAttribute('aria-label',$('metric').selectedOptions[0].textContent+' по дням');
 const add=(tag,attrs)=>{
  const n=document.createElementNS(svg.namespaceURI,tag);
  for(const [k,v]of Object.entries(attrs))n.setAttribute(k,v);svg.append(n);return n;
 };
 const x=i=>3+314*rows[i].ix/(series.length-1),y=i=>max===min?53:99-91*(rows[i].value-min)/(max-min);
 const d=rows.map((b,i)=>(i&&b.ix===rows[i-1].ix+1?'L':'M')+x(i)+' '+y(i)).join(' ');
 if(series.length===rows.length)add('path',{d:d+' L317 105 L3 105 Z',fill:'#eff5ff'});
 add('path',{d,fill:'none',stroke:'#285ee3','stroke-width':1.9,'stroke-linejoin':'round'});
 if(rows.length!==series.length)rows.forEach((v,i)=>add('circle',{r:1.75,cx:x(i),cy:y(i),fill:'#285ee3'}));
 const dot=add('circle',{r:3.7,fill:'#245bec',stroke:'white','stroke-width':1.5});
 const show=i=>{dot.setAttribute('cx',x(i));dot.setAttribute('cy',y(i));info.textContent=date(rows[i].Day)+' · '+quote(rows[i].value)+(metric==='Price'&&rows[i].Funding!=null?' · SWAP '+quote(rows[i].Funding):'')};
 svg.onpointermove=e=>{
  const px=320*(e.clientX-svg.getBoundingClientRect().left)/svg.getBoundingClientRect().width;
  show(rows.reduce((best,row,i)=>Math.abs(x(i)-px)<Math.abs(x(best)-px)?i:best,0));
 };
 svg.onpointerleave=()=>show(rows.length-1);show(rows.length-1);
 wrap.append(svg,line(el('small',date(series[0].Day)),el('small',date(last))),info);dst.append(wrap);
 if(last&&last>snapshot.Day)dst.append(hint('Дневная история свежее снимка рынка. Цена вверху относится к '+date(snapshot.Day)+'.'));
 if(trend.Warning)dst.append(hint('Сохранённая история · '+trend.Warning));
}
let chartTimer;
function loadChart(){
 const k=selected;
 if(area!=='market'||!k||!$('trendBox')||trendKey===k&&Date.now()<trendDue)return;
 const rev=++chartVersion;
 clearTimeout(chartTimer);trendKey=k;trend=null;trendDue=Date.now()+HISTORY_TTL;paintTrend();
 chartTimer=setTimeout(async()=>{
  try{
   for(const online of [false,true]){
    const res=await api.Chart(k,online);
    if(rev!==chartVersion)return;
    if(res.Rows?.length||online){trend=res;paintTrend()}
    if(res.Warning)trendDue=Date.now()+3*60000;
   }
  }catch(e){if(rev===chartVersion){trend={Warning:explain(e)};trendDue=Date.now()+180000;paintTrend()}}
 },250);
}
function field(label,input){
 const wrap=el('label',label);wrap.append(input);return wrap;
}
function numberInput(value,step='any'){
 const x=el('input');x.type='number';x.step=step;x.value=value??'';return x;
}
function editCash(){
 const cash=numberInput(register.Cash||'',0.01),error=el('div',undefined,'minus');error.id='orderError';
 modal('Капитал для сравнения',field('Внесённая сумма, ₽',cash),hint('Сумма взносов за вычетом выводов. К ней программа прибавляет результат сделок и начисления. Значение 0 отключает оценку средств и НПР.'),error,
 button('Сохранить',async()=>{
  if(!Number.isFinite(cash.valueAsNumber)||cash.valueAsNumber<0||!cash.checkValidity()){error.textContent='Укажите сумму в рублях с точностью до копейки.';return}
  if(await commit(r=>r.Cash=cash.valueAsNumber))$('modal').close();
 },'primary'));
}
function order(key,index=-1,offset=null){
 const old=register.Operations[index];
 let target=key||selected||listings[0]?.Key;
 const spec=el('div',undefined,'note'),err=el('div',undefined,'minus');err.id='orderError';
 const query=el('input');query.type='search';query.placeholder='Поиск серии по коду или названию';
 const pick=el('select');pick.id='orderCode';
 const dir=options([['1','Покупка'],['-1','Продажа']],(old?.Lots??(offset?-offset.Lots:1))>0?'1':'-1',()=>{},'Направление');
 const size=numberInput(Math.abs(old?.Lots??offset?.Lots??1),1);size.id='orderSize';size.min=1;size.max=statusInfo.MaxLots;
 const when=el('input');when.type='date';when.value=old?.Day||moscowDay();when.max=snapshot.Day>moscowDay()?snapshot.Day:moscowDay();when.id='orderDay';
 const px=numberInput(old?.Price??byKey.get(target)?.Price);px.id='orderPrice';
 const describe=()=>{
  const l=byKey.get(target);
  spec.textContent=l?l.Code+' · '+l.Name+' · '+markLabel(l)+' · '+quote(l.Price)+' · Последний день торгов '+exp(l):'Нет свежей спецификации. Проверьте код и цену.';
 };
 const fill=()=>{
  const term=query.value.trim().toUpperCase();
  const opts=listings.filter(l=>[l.Code,l.Asset,l.Name,l.Title].join(' ').toUpperCase().includes(term));
  opts.sort((a,b)=>Number(b.Code.toUpperCase()===term)-Number(a.Code.toUpperCase()===term)||a.Code.localeCompare(b.Code));
  pick.replaceChildren(...opts.map(l=>new Option(l.Code+'  ·  '+l.Name,l.Key)));
  if(target&&!term&&!byKey.has(target))pick.add(new Option(target.split('/').pop(),target));
  if(!term&&target)pick.value=target;
  target=pick.value;describe();
 };
 query.oninput=()=>{fill();px.value=byKey.get(target)?.Price??''};
 pick.onchange=()=>{target=pick.value;px.value=byKey.get(target)?.Price??'';describe()};
 fill();if(offset){query.hidden=true;pick.disabled=true}
 const form=el('div',undefined,'order-grid');
 form.append(field('Направление',dir),field('Контракты',size),field('Цена сделки',px),field('Торговый день',when));
 const ok=button(old?'Сохранить изменения':'Записать сделку',async()=>{
  if(!target||!Number.isInteger(size.valueAsNumber)||!size.checkValidity()||!Number.isFinite(px.valueAsNumber)||!when.value||!when.checkValidity()){err.textContent='Проверьте инструмент, целое количество, цену и дату.';return}
  const l=byKey.get(target);
  if(l?.FirstDay&&when.value<l.FirstDay){err.textContent='Эта серия ещё не торговалась в выбранную дату.';return}
  if(l?.Expiry&&when.value>l.Expiry){err.textContent='Дата позже последнего торгового дня серии.';return}
  const op={Key:target,Day:when.value,Lots:+dir.value*size.valueAsNumber,Price:px.valueAsNumber};
  if(await commit(r=>{if(index>=0)r.Operations[index]=op;else r.Operations.push(op)})){
    $('modal').close();logMode='open';selectArea('ledger');
  }
 },'primary');
 modal(old?'Изменить сделку':offset?'Закрыть позицию':'Добавить сделку',query,field('Серия',pick),spec,form,
  hint('Проверьте фактическую цену и торговый день. Встречная сделка уменьшит позицию. Поручение брокеру не отправляется.'),err,ok);
}
function removeOp(i){
 const o=register.Operations[i];
 modal('Удалить сделку?',hint(o.Key.split('/').pop()+' · '+date(o.Day)+' · '+fmt(o.Lots)+' по '+quote(o.Price)+'. Остальные сделки будут пересчитаны.'),
 line(button('Отмена',()=>$('modal').close()),button('Удалить',async()=>{if(await commit(r=>r.Operations.splice(i,1)))$('modal').close()},'primary')));
}
function inspect(key){
 if(!byKey.has(key))return;
 selected=key;typed=byKey.get(key).Code;$('lookup').value=typed;$('group').value='all';segment='all';tabs('universes',segment);pageIndex=0;
 selectArea('market');
}
function singleFillScenario(){
 const ops=register.Operations;
 if(!ops.length||!register.Cash||ops.length!==held.size||ops.some(o=>!codes.includes(o.Key.split('/').pop())))return null;
 return {cash:register.Cash,level:'H',legs:ops.map(o=>{
  const code=o.Key.split('/').pop();
  return {code,price:o.Price,date:o.Day,dir:Math.sign(o.Lots),lots:Math.abs(o.Lots),rate:proposed(code)};
 })};
}
function drawLedger(){
 const a=inventory,hs=a.Rows.filter(h=>h.Lots);
 const cov=n=>fmt(n)+' из '+fmt(hs.length)+' позиций';
 $('ledgerStamp').textContent='Капитал '+(register.Cash?cashRu(register.Cash):'не задан')+' · '+fmt(register.Operations.length)+' сделок · Снимок '+date(snapshot.Day);
 const cards=kpis(['Открыто · от цены',cashRu(a.Move),cov(a.Marked)+' · оценка',pnlColor(a.Move)],['Закрыто · от цены',cashRu(a.Closed),a.ArchivedTicks?.length?'Есть архивные шаги':'По текущей стоимости шага',pnlColor(a.Closed)],['Справочное ГО',cashRu(a.Margin),cov(a.WithMargin)]);
 $('accountView').replaceChildren(cards);
 if(a.ArchivedTicks?.length)$('accountView').append(hint('Для закрытых серий использована последняя сохранённая стоимость шага. '+a.ArchivedTicks.join(', ')));
 if(register.Cash&&hs.length){
  $('accountView').append(kpis(['Средства · оценка',cashRu(a.Equity),'С учётом начислений'],['НПР1 · оценка',cashRu(a.NPR1),'Средства минус ГО',pnlColor(a.NPR1)],['НПР2 · оценка',cashRu(a.NPR2),'Средства минус ½ ГО',pnlColor(a.NPR2)]));
  if(a.Issue)$('accountView').append(hint(a.Issue));
 }
 if(register.Cash&&a.Margin!=null){
  const k=el('div',undefined,'coverage');
  const ratio=a.Margin/register.Cash;
  const fill=el('div'),c=el('i');c.style.width=Math.min(ratio*100,100)+'%';fill.append(c);
  k.append(el('span','ГО от взноса'),fill,toned(ratio>1?-1:null,percent(ratio*100)));$('accountView').append(k);
 }
 if(a.Carry?.length){
  const box=el('div',undefined,'carry-summary');
  box.append(el('b','Начисления по журналу'));
  for(const f of a.Carry)box.append(el('span',f.Code+' · '+(f.Issue||((f.Contribution==null?'фандинг неизвестен':'фандинг '+cashRu(f.Contribution))+(f.Adjustment?' · поправка '+cashRu(f.Adjustment):'')+' по '+date(f.Until)))));
  $('accountView').append(box);
 }
 const host=$('holdings');host.replaceChildren();tabs('logMode',logMode);
 const actions=$('ledgerActions');actions.replaceChildren();
 if(hs.length&&logMode==='open'){
  const transfer=button('В анализ риска →',()=>modelFrom(hs.map(h=>({...freshLeg(h.Code),lots:Math.abs(h.Lots),dir:Math.sign(h.Lots)})),register.Cash),'link');
  transfer.title='Проверить текущий состав на прошлых ценах входа. Без заданного взноса сохраняется капитал модели.';
  actions.append(transfer);
 }
 const fx=singleFillScenario();
 if(fx&&logMode==='open')actions.append(button('Сценарий по ценам входа →',()=>{
    draft=structuredClone(fx);changeBook();drawBook();selectArea('research');goSection('book');
    bookMsg('Параметры перенесены из журнала. Проверьте их и сохраните сценарий для расчёта. Последующие операции журнала его не меняют.');
 },'link'));
 if(logMode==='log'){
  const ops=register.Operations.map((o,i)=>({...o,i})).sort((a,b)=>b.Day.localeCompare(a.Day)||b.i-a.i);
  if(!ops.length){host.append(hint('Записанных сделок пока нет.'));return}
  host.append(grid(['Дата','Серия','Операция','Контракты','Цена',''],ops.map(o=>[date(o.Day),o.Key.split('/').pop(),toned(o.Lots,o.Lots>0?'Покупка':'Продажа'),fmt(Math.abs(o.Lots)),quote(o.Price),
   line(button('Изменить',()=>order(o.Key,o.i),'link'),button('Удалить',()=>removeOp(o.i),'link minus'))])));
  return;
 }
 if(!hs.length){
  const blank=el('div',undefined,'empty-ledger');
  blank.append(title('Нет открытых позиций'),hint('Запишите покупку или продажу. Чтобы отслеживать контракт без сделки, добавьте его в избранное.'),button('К рынку',()=>selectArea('market')));
  host.append(blank);return;
 }
 host.append(grid(['Контракт','Позиция','Средняя','Цена ISS','От цены, ₽','ГО, ₽','Окончание торгов',''],hs.map(h=>{
  const l=byKey.get(h.Key);
  const name=button(h.Code,()=>inspect(h.Key),'link');name.disabled=!l;
  const actions=line(button('＋',()=>order(h.Key)),button('Закрыть',()=>order(h.Key,-1,h)));
  actions.firstChild.setAttribute('aria-label','Ещё сделка по '+h.Code);
  return [name,toned(h.Lots,(h.Lots>0?'Лонг ':'Шорт ')+fmt(Math.abs(h.Lots))),quote(h.Average),l?stack(quote(l.Price),markLabel(l)):'—',toned(h.OpenRub,cashRu(h.OpenRub)),cashRu(h.Margin),l?exp(l):'—',actions];
 })));
 const issues=new Map();
 for(const h of hs){
  const note=h.Issue||(!h.Margin?'Нет опубликованного ГО':'');
  if(note)issues.set(note,[...(issues.get(note)||[]),h.Code]);
 }
 for(const [text,items] of issues)host.append(hint(items.join(', ')+' · '+text+'.'));
 if(a.Closed==null)host.append(hint('Для части закрытых сделок нет актуальной стоимости шага. Подробности в журнале.'));
}
async function initDesk(){
 tabHandler('areas',selectArea);
 tabHandler('universes',v=>{segment=v;pageIndex=0;tabs('universes',v);drawMarket(true);loadChart()});
 tabHandler('logMode',v=>{logMode=v;drawLedger()});
 $('lookup').oninput=e=>{typed=e.target.value;pageIndex=0;drawMarket(true);loadChart()};
 $('group').onchange=()=>{pageIndex=0;drawMarket(true);loadChart()};
 $('newOrder').onclick=()=>order();$('cashEdit').onclick=editCash;
 const [s,r]=await Promise.all([api.Catalogue(),api.Register()]);
 applySnapshot(s);register=r;register.Stars??=[];register.Operations??=[];
 if(!register.Version&&savedBook){
  await commit(record=>{
   record.Cash=savedBook.cash;
   record.Operations=savedBook.legs.map(p=>({Key:idOf(p.code),Lots:p.dir*p.lots,Price:p.price,Day:p.date}));
  });
 }
 await revalue();
 selectArea('market');
 poll();
}
