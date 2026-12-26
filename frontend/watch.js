'use strict';
// Only the native monitor polls ISS. The UI reads its last completed result.
let watchState={},readingWatch=false,mirrorIssue='',mirrorQueue=Promise.resolve(),lastMirror='';
let riskKind='margin',riskSerial=0,riskWait,riskBefore=[0],nextRisk=0;
const rateLabel=v=>v==null?'—':(100*v).toLocaleString('ru-RU',{maximumFractionDigits:6})+'%';
const riskStamp=t=>t?date(t.slice(0,10))+' '+t.slice(11,19):'—';
const fullStamp=t=>t?new Date(t).toLocaleString('ru-RU',{timeZone:'Europe/Moscow'}):'—';
const categories=[['H','H · КПУР'],['M','M · КСУР'],['L','L · КНУР'],['E','E']];
async function restoreWorkspace(){
 try{
  const copy=JSON.parse((await api.Workspace())||'{}');
  if(!localStorage.getItem(key)&&Array.isArray(copy.model?.positions)&&copy.model.positions.length&&
     copy.model.positions.every(p=>typeof p?.code==='string'&&p.code.length<=100&&[1,-1].includes(p.dir))){
   localStorage.setItem(key,JSON.stringify(copy.model));cfg=copy.model;
  }
  if(!localStorage.getItem(bookKey)&&Array.isArray(copy.book?.legs)&&copy.book.legs.length){
   localStorage.setItem(bookKey,JSON.stringify(copy.book));
  }
  mirrorWorkspace();
 }catch(e){mirrorIssue=explain(e)}
}
function mirrorWorkspace(){
 try{
  const raw=JSON.stringify({model:JSON.parse(localStorage.getItem(key)),book:JSON.parse(localStorage.getItem(bookKey))});
  if(lastMirror===raw)return;
  lastMirror=raw;
  mirrorQueue=mirrorQueue.then(()=>api.SaveWorkspace(raw)).then(()=>{mirrorIssue=''}).catch(e=>{
   if(lastMirror===raw)lastMirror='';
   mirrorIssue=explain(e);
  });
 }catch(e){mirrorIssue=explain(e)}
}
function initWatch(){
 $('preferences').onclick=watchSettings;
 $('bookAlerts').onclick=watchSettings;
 $('watchEvents').onclick=watchDetails;
 for(const [id,label] of [...categories,['','Все уровни']])$('riskLevel').add(new Option(label,id));
 tabHandler('riskKind',k=>{
  riskKind=k;tabs('riskKind',k);$('riskLevel').hidden=k==='margin';
  $('riskSearch').placeholder=k==='margin'?'Код или базовый актив':'Базовый актив';
  $('riskSearch').value='';loadRisk(true);
 });
 for(const id of ['riskLevel','riskPortfolio','riskMode'])$(id).onchange=()=>loadRisk(true);
 $('riskSearch').oninput=()=>{clearTimeout(riskWait);riskSerial++;riskWait=setTimeout(()=>loadRisk(true),180)};
 $('riskPrev').onclick=()=>{if(riskBefore.length>1){riskBefore.pop();loadRisk()}};
 $('riskNext').onclick=()=>{if(nextRisk){riskBefore.push(nextRisk);loadRisk()}};
}
function appendWatchStatus(box){
 const w=watchState;
 box.append(pair('Проверка журнала, МСК',stampRu(w.Evaluated)),pair('История журнала, МСК',stampRu(w.ArchiveAt)),
  pair('Ставки и лимиты, МСК',stampRu(w.RatesAt)),pair('Торговая дата ставок',date(w.RatesDay)));
 for(const issue of [w.ArchiveIssue,w.LevelsIssue,w.StoreIssue,w.BackupIssue,w.AlertIssue,mirrorIssue])if(issue)box.append(hint(issue));
 box.append(button('Проверка данных по позициям →',watchDetails,'link'));
}
async function poll(){
 if(readingWatch)return;
 readingWatch=true;
 try{
  const w=await api.Monitor(),old=watchState;
  const update=w.Received&&w.Received!==snapshot.Received;
  watchState=w;polling=w.Polling;lastPoll=w.Checked;nextPoll=w.Next;
  const statusChanged=problem!==w.MarketIssue||old.Polling!==w.Polling||old.Checked!==w.Checked||old.Evaluated!==w.Evaluated||old.View?.Message!==w.View?.Message||old.View?.Stale!==w.View?.Stale;
  problem=w.MarketIssue||'';
  if(!old.Options&&w.Options.Level)$('riskLevel').value=w.Options.Level;
  if(update){
   applySnapshot(await api.Catalogue());await getUniverse();
   if(cfg.fixedStep&&section!=='stress'&&section!=='book')queue();
  }
  if(update||w.Evaluated!==old.Evaluated)await revalue();
  if(update||statusChanged)paintStatus();
  if(statusChanged||old.Options?.Level!==w.Options.Level||w.AlertIssue!==old.AlertIssue||w.BackupIssue!==old.BackupIssue||w.StoreIssue!==old.StoreIssue){
   drawWatchBar();drawWarning();
  }
  if(area==='risk'&&(update||w.StoreIssue!==old.StoreIssue||w.Cursor!==old.Cursor||w.RatesAt!==old.RatesAt||w.LevelsIssue!==old.LevelsIssue))loadRisk(false,true);
 }catch(e){
  problem=explain(e);paintStatus();
  const dst=$('warning');dst.hidden=false;dst.textContent='Не удалось проверить состояние портфеля. '+problem;
 }finally{readingWatch=false}
}
function drawWarning(){
 const w=watchState,v=w.View||{},dst=$('warning');
 const alert=(v.Lines?.length||held.size)&&(v.Stale||v.Severity);
 const error=w.AlertIssue||w.BackupIssue||w.StoreIssue||mirrorIssue;
 dst.hidden=!alert&&!error;
 if(dst.hidden)return;
 const note=alert?'Портфель · '+(v.Stale?'данные устарели или неполны. Проверьте оценку.':v.Message+'. Проверьте счёт у брокера.'):error;
 dst.replaceChildren(el('span',note),button('Подробнее →',alert?watchDetails:watchSettings,'link'));
}
function drawWatchBar(){
 const w=watchState,v=w.View||{},dst=$('watchBar');
 const note=!w.Running?'Мониторинг запускается':!w.Evaluated?'Первая проверка':v.Stale?'Нужна проверка данных':v.Message;
 const state=el('b',note,v.Stale||v.Severity?'minus':'');
 const more=v.ReservePct==null?'':' · Запас '+percent(v.ReservePct)+' от ГО';
 dst.replaceChildren(line(state,el('span',stampRu(w.Evaluated)+' МСК'+more,'muted')),
  line(button('Проверка данных',watchDetails,'link'),button('Настроить',watchSettings,'link')));
}
function watchDetails(){
 const w=watchState,v=w.View||{},items=v.Lines||[],events=w.Events||[],box=el('div');
 const intro=el('div',undefined,'watch-intro');
 intro.append(pair('Проверка, МСК',fullStamp(w.Evaluated)),pair('Оценка по свежим данным, МСК',fullStamp(w.LastGood)),
  pair('Запас до НПР1',cashRu(v.NPR1)+(v.ReservePct==null?'':' · '+percent(v.ReservePct)+' от ГО')));
 box.append(intro);
 if(v.Stale){box.append(el('p','Оценка может быть устаревшей. Сигналы о пересечении порогов приостановлены.','warn-card'));if(v.NPR1==null&&v.Message)box.append(hint(v.Message))}
 else if(v.Message)box.append(hint(v.Message));
 if(items.length){
  box.append(grid(['Контракт','Источник · МСК','ГО · IMTIME','MR1 · '+w.Options.Level,'ВМ по','Фандинг по'],
   items.map(l=>[stack(l.Code,(l.Lots>0?'Лонг ':'Шорт ')+fmt(Math.abs(l.Lots))),stack(l.Basis||'—',date(l.Day)+' '+(l.QuoteTime||'')),
    stack(cashRu(l.Margin),riskStamp(l.IMTime)),stack(rateLabel(l.Rate),date(l.RateDay)),date(l.VMThrough),date(l.FundedUntil)])));
  for(const l of items){
   const extra=l.Rate==null?'нет MR1':l.RateDay!==l.Day?'MR1 за другую дату':'';
   if(l.Issue||extra)box.append(hint([l.Code,l.Issue,extra].filter(Boolean).join(' · ')));
  }
  box.append(hint('LAST проверяется для каждого контракта. Порог давности '+fmt(w.Options.MaxAge)+' мин действует и вне торговых часов. Для оценки НПР используется справочное ГО на контракт. MR1 показана для сравнения.'));
 }
 for(const issue of [w.MarketIssue,w.ArchiveIssue,w.LevelsIssue,w.StoreIssue,w.AlertIssue,w.BackupIssue,mirrorIssue])if(issue)box.append(hint(issue));
 const jump=button('Параметры портфеля →',()=>{
  $('modal').close();$('riskPortfolio').checked=true;$('riskSearch').value='';$('riskMode').value='latest';selectArea('risk');
 },'link');
 box.append(line(jump,button('Настройки',watchSettings,'link')),title('Последние события'));
 if(events.length)box.append(grid(['Получено, МСК','Событие'],events.map(e=>[fullStamp(e.When),e.Text])));
 else box.append(hint('Событий пока нет. Уведомления Windows можно включить в настройках.'));
 modal('Контроль портфеля',box);
}
function flag(label,value,id){
 const box=el('label',undefined,'inline'),input=el('input');
 input.type='checkbox';input.checked=value;input.id=id;box.append(input,el('span',label));return box;
}
async function watchSettings(){
 try{
  const [desktop,backup,w]=await Promise.all([api.Desktop(),api.Backups(),api.Monitor()]);
  const o=w.Options,form=el('form'),fields=el('div',undefined,'order-grid'),list=el('div',undefined,'option-list');
  form.id='watchForm';
  const number=(name,value,lo,hi,step,id)=>{
   const x=numberInput(value,step);Object.assign(x,{id,min:lo,max:hi,required:true});fields.append(field(name,x));return x;
  };
  const relative=number('Запас, % от ГО',o.Percent,0,500,'any','watchPct');
  const absolute=number('Запас, ₽',o.Rubles,0,1e12,0.01,'watchRub');
  const age=number('Давность LAST, мин',o.MaxAge,5,1440,1,'watchAge');
  const level=options(categories,o.Level,()=>{},'Уровень ISS');
  fields.append(field('Уровень ставок ISS',level));
  list.append(flag('Сообщать о потере и восстановлении данных',o.DataLoss,'notifyLoss'),
   flag('Отмечать изменения ГО и ставок портфеля',o.Changes,'notifyChanges'),
   flag('Показывать уведомления Windows',o.Notify,'nativeAlerts'),
   flag('При закрытии окна сворачивать в трей',desktop.CloseToTray,'tray'),
   flag('Запускать при входе в Windows',desktop.Autostart,'login'));
  const summary=el('div'),msg=el('p',undefined,'minus'),save=button('Сохранить',null,'primary');
  save.type='submit';msg.setAttribute('role','status');
  const update=b=>{
   summary.replaceChildren(pair('Последняя копия · '+fmt(b.Count)+' всего',fullStamp(b.Last)),hint(b.Directory));
   if(b.Issue)summary.append(hint(b.Issue));
  };
  update(backup);
  const make=button('Создать копию',async()=>{
   msg.textContent='';make.disabled=true;
   try{mirrorWorkspace();await mirrorQueue;if(mirrorIssue)throw Error(mirrorIssue);const b=await api.BackupNow();update(b);summary.append(hint('Сохранено · '+b.Name))}
   catch(e){msg.textContent=explain(e)}finally{make.disabled=false}
  });make.type='button';make.id='backupButton';
  const cancel=button('Отмена',()=>$('modal').close());cancel.type='button';
  form.append(title('Запас до НПР1'),fields,hint('Предупреждение срабатывает при достижении любого включённого порога. Ноль отключает этот порог. Отрицательные НПР проверяются всегда. Уровень ISS влияет только на показ ставок и отслеживание их изменений.'),
   title('Фоновая работа'),list,hint('Контроль ведётся по открытым позициям журнала. Программа должна быть запущена. Для полного выхода нажмите правой кнопкой на значок в трее и выберите «Выход».'));
  for(const issue of [desktop.Issue,w.AlertIssue,w.BackupIssue,w.StoreIssue,mirrorIssue])if(issue)form.append(hint(issue));
  form.append(line(title('Резервные копии'),make),summary,hint('Автоматическая копия создаётся раз в день. Хранятся последние семь копий. Ручные копии остаются до удаления.'),msg,line(cancel,save));
  form.onsubmit=async e=>{
   e.preventDefault();save.disabled=true;msg.textContent='';
   try{
    const tray=$('tray').checked,login=$('login').checked;
    const opts={Level:level.value,Percent:relative.valueAsNumber,Rubles:absolute.valueAsNumber,MaxAge:age.valueAsNumber,
     Notify:$('nativeAlerts').checked,DataLoss:$('notifyLoss').checked,Changes:$('notifyChanges').checked};
    if(tray!==desktop.CloseToTray||login!==desktop.Autostart)await api.SetDesktop(tray,login);
    await api.SetWatch(opts);if($('riskLevel').value===o.Level&&opts.Level!==o.Level){$('riskLevel').value=opts.Level;if(area==='risk')loadRisk(true)}if(form.isConnected)$('modal').close();poll();
   }catch(err){msg.textContent=explain(err)}finally{save.disabled=false}
  };
  modal('Настройки',form);
  $('tray').disabled=!desktop.Available;
 }catch(e){modal('Настройки недоступны',hint(explain(e)))}
}

function showRisk(row){
 const m=row.Kind==='margin',toText=(k,v)=>k==='Margin'?cashRu(v):k.startsWith('MR')?rateLabel(v):quote(v);
 const keys=m?['Margin']:['MR1','MR2','MR3','LK1','LK2'];
 const head=m?row.Code+' · '+row.Asset:row.Asset+' · '+row.Level;
 const compare=grid(['Параметр','До','Значение в записи'],keys.map(k=>{
  const cur=row.Current[k],old=row.Previous?.[k];
  return [k==='Margin'?'ГО на контракт':k,toText(k,old),row.Previous&&cur!==old?el('b',toText(k,cur),'changed'):toText(k,cur)];
 }));
 const rows=[pair('Торговая дата',date(row.Date)),pair('Получено программой, МСК',fullStamp(row.Observed)),pair(m?'IMTIME, МСК':'UPDATETIME, МСК',riskStamp(row.Stamp))];
 if(row.FirstObserved&&row.FirstObserved!==row.Observed)rows.push(pair('Значение впервые замечено, МСК',fullStamp(row.FirstObserved)));
 if(m)rows.push(pair('Последний день торгов',exp(row)));
 rows.push(compare);
 if(row.Impact!=null)rows.push(pair('Изменение ГО при нынешнем количестве контрактов',cashRu(row.Impact)));
 rows.push(hint(m?'Показано справочное INITIALMARGIN для одного контракта. Влияние рассчитано для текущего остатка без пересчёта остальных позиций.':'MR1–MR3 указаны в процентах. Лимиты LK1 и LK2 приведены в единицах ISS. Уровни концентрации не применяются к оценке портфеля.'));
 rows.push(button('Вся история по коду →',()=>{
  $('modal').close();$('riskSearch').value=row.Code||row.Asset;
  $('riskMode').value='all';if(!m)$('riskLevel').value=row.Level;loadRisk(true);
 },'link'));
 modal(head,...rows);
}
async function loadRisk(reset=false,background=false){
 if(reset)riskBefore=[0];
 const seq=++riskSerial,w=watchState,margin=riskKind==='margin',mode=$('riskMode').value;
 const q={Kind:riskKind,Level:margin?'':$('riskLevel').value,Search:$('riskSearch').value.trim(),
  Latest:mode==='latest',ChangesOnly:mode==='changes',Portfolio:$('riskPortfolio').checked,Before:riskBefore.at(-1)};
 $('riskStamp').textContent=margin?'ISS · INITIALMARGIN · Рынок обновлён '+fullStamp(snapshot.Received)+' МСК':
  'ISS · rclimits · '+(w.RatesAt?fmt(w.RatesCount)+' строк · '+fullStamp(w.RatesAt)+' МСК':'Ожидаем первую проверку ставок');
 const error=$('riskIssue'),issue=margin?w.StoreIssue:w.LevelsIssue;
 error.hidden=!issue;error.textContent=issue?'Показаны сохранённые наблюдения. '+issue:'';
 const box=$('riskData');
 $('riskNext').disabled=true;$('riskPrev').disabled=true;
 try{
  const result=await api.RiskLog(q);
  if(seq!==riskSerial)return;
  const items=result.Items||[],wrap=box.querySelector('.scroll'),offset=background?wrap?.scrollTop||0:0;
  const more=margin?['ГО, ₽','Ранее, ₽','Влияние на ГО портфеля, ₽']:['MR1','MR2','MR3','LK1','LK2'];
  const header=[margin?'Контракт':'Базовый актив','Торговая дата',...more,q.Latest?'Изменение':'Наблюдение',q.Latest?'Проверено, МСК':'Получено, МСК'];
  const rows=items.map(r=>{
   const v=r.Current,moneyChange=r.Impact;
   const id=button(r.Code||r.Asset,()=>showRisk(r),'link');
   const code=el('div',undefined,'cell');code.append(id,el('small',margin?r.Asset:'Уровень '+r.Level));
   const vals=margin?[cashRu(v.Margin),cashRu(r.Previous?.Margin),toned(-moneyChange,moneyChange>0?'+'+cashRu(moneyChange):cashRu(moneyChange))]:
    ['MR1','MR2','MR3','LK1','LK2'].map(k=>{
     const val=k.startsWith('MR')?rateLabel(v[k]):quote(v[k]);
     return r.Previous&&r.Previous[k]!==v[k]?el('b',val,'changed'):val;
    });
   return [code,date(r.Date),...vals,q.Latest?(r.Previous?stack(r.Reason,fullStamp(r.FirstObserved)):'—'):(r.Previous?r.Reason:'Первое'),fullStamp(r.Observed)];
  });
  if(rows.length){
   const sc=grid(header,rows);box.replaceChildren(sc);sc.scrollTop=offset;
  }else{
   const empty=el('div',undefined,'empty-ledger');
   empty.append(title(q.Portfolio&&!held.size?'Нет открытых позиций':q.ChangesOnly?'Изменений по фильтру пока нет':'Нет наблюдений по фильтру'),
    hint(q.Portfolio&&!held.size?'Добавьте сделку в портфель или снимите фильтр.':q.Search?'Проверьте код или снимите фильтры.':'Первые значения появятся при успешной загрузке ISS. Дубли не записываются.'));
   box.replaceChildren(empty);
  }
  nextRisk=result.More?items.at(-1).ID:0;
  $('riskCaption').textContent=q.Latest?'Последнее наблюдение каждого кода. Даты могут отличаться.':q.ChangesOnly?'Изменения идут от новых к старым. Первая запись исключена.':'Первые значения и все замеченные изменения.';
 }catch(e){
  if(seq!==riskSerial)return;
  nextRisk=0;box.replaceChildren(hint('Не удалось прочитать историю. '+explain(e)));
 }
 $('riskPageNo').textContent='Стр. '+riskBefore.length;
 $('riskNext').disabled=!nextRisk;$('riskPrev').disabled=riskBefore.length<2;
}
