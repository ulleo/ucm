const $=s=>document.querySelector(s)
const tv=$('#tv'),ui=$('#ui'),demo=$('#demo'),compare=$('#comparer')
const query=new URL(location.href).searchParams
const paths={
 book:'M12 7Q8 3 2 5v14q5-2 10 1 5-3 10-1V5q-6-2-10 2v13M6 8l3 1M6 12l3 1',
 clock:'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M12 7v5l3 2',
 history:'M3 11a9 9 0 1 1 2 7M3 5v6h6m3-4v5l3 2',
 folder:'M3 5a1 1 0 0 1 1-1h5l2.5 3H20a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z',
 settings:'M3 7h4m4 0h10M3 17h10m4 0h4M11 7a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 17a2 2 0 1 1-4 0 2 2 0 1 1 4 0',
}
const icon=n=>`<svg viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.8" fill="none" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${paths[n]}"/></svg>`
const groups=['最近更新','最近阅读','甲','乙','多作者','十二月的蓝色邮局与海岸线联合创作社','山田晴','七月','南风社','午后茶会','叶子','未分组','白夜','木棉','星野工作室','森屿','青柠社','拾光','海边小屋','南街','明日绘本研究所','风铃','纸上旅行','夜行列车','空分组']
const names=['四季','雨','环轨之外','海街电车','鲸落之夜','柠檬汽水','灯塔来信','长街初雪','森林里的巨人','兜风去','风的和弦','午夜来客','追风','金鱼花火']
const authors=['林小满','水川','陆遥','悠子','今井青','和夏','灯里','钟晚','陈野','久木','西川澪','木村','阿澄','浅川']
const books=names.map((title,id)=>{
 const series=[0,2,4,6,8,10,12].includes(id)
 const labels=id===0?['第 1 章','第 2–3 章','第 4 章','特典']:series?['第 1 章','第 2 章','第 3 章']:['单本']
 const chapters=labels.map((name,i)=>({name,ok:![5,11].includes(id)&&!(id===0&&i===2),pages:id===0?[4,18,4,3][i]:6}))
 return {id,title,chapters,series,author:authors[id],groups:id===0?[2,3]:[id+1],ok:chapters.some(c=>c.ok)}
})
for(let g=15;g<groups.length-1;g++)books[(g-14)%books.length].groups.push(g)
const progress=new Map()
let tick=0,view='shelf',category=0,menu=0,rail=false,index=0,startRow=0,scrollY=0,booksShown=books
let book,detailFocus,toastTimer
const frame = window.interfaceDemo(demo,()=>{
 demo.hidden=true
 ui.hidden=false
 view='shelf'
 shelf()
})
function openSettings(box){
 view='demo'
 setVariantLabel()
 demo.hidden=false
 ui.hidden=true
 frame.open(box)
}
function pic(id){
 const n=id<6?3:4,k=id<6?id:id-6
 return `<span class="pic${n===4?' more':''}" style="background-position:${k%n*100/(n-1)}% ${Math.floor(k/n)*100}%"></span>`
}
function cover(b,badge=true){
 return `<span class="cover">${pic(b.id)}${!badge?'':!b.ok?'<span class="badge muted">未入库</span>':b.series?'<span class="badge">系列</span>':''}</span>`
}
function clearNotice(){
 clearTimeout(toastTimer)
 $('#toast').textContent=''
}
function notify(t){
 clearNotice()
 $('#toast').textContent=t
 toastTimer=setTimeout(()=>$('#toast').textContent='',1650)
}
function hint(key,label){return `<span><i>${key}</i>${label}</span>`}
function focusItem(){
 const button=ui.querySelector('.here')
 if(button)button.focus({preventScroll:true})
}
function action(id,label,cls,here=false){
 return `<button tabindex="-1" data-action="${id}" class="${cls}${here?' here':''}">${label}</button>`
}
function choose(i){
 category=menu=i
 booksShown=i===0?books:i===1?
  books.filter(b=>progress.has(b.id)).sort((a,b)=>progress.get(b.id).tick-progress.get(a.id).tick):
  books.filter(b=>b.groups.includes(i))
 index=startRow=0
 rail=!booksShown.length
 shelf()
}
function shelf(){
 view='shelf'
 clearNotice()
 setVariantLabel()
 const nav=(name,i)=>action(`menu:${i}`,icon(i===0?'clock':i===1?'history':'folder')+`<span>${name}</span>`,category===i?'chosen':'',rail&&i===menu)
 const row=Math.floor(index/5)
 if(row<startRow)startRow=row
 if(row>startRow+1)startRow=row-1
 const tiles=booksShown.slice(startRow*5,startRow*5+10).map((b,i)=>{
  const pos=startRow*5+i
  return action('card:'+pos,cover(b)+`<b>${b.title}</b>`,'tile',!rail&&index===pos)
 }).join('')
 const empty=`<div class="empty">${icon(category===1?'history':'folder')}<h2>${category===1?'还没有阅读记录':'这个分组还没有漫画'}</h2>在左侧选择其他分类</div>`
 const desc=rail?(menu===groups.length?'切换界面模式':'按确认进入分类'):booksShown[index].author
 ui.innerHTML=`<div class="screen">
  <nav class="rail"><div class="brand">${icon('book')}ucm Viewer</div>
   ${groups.slice(0,2).map(nav).join('')}
   <div class="section">作者与社团</div>
   <div class="categories">${groups.slice(2).map((name,i)=>nav(name,i+2)).join('')}</div>
   <div class="settings">${action('settings',icon('settings')+'<span>设置</span>','',rail&&menu===groups.length)}</div>
  </nav>
  <div class="shelf">
   <div class="top"><h1>${groups[category]}</h1><div class="connection">已连接 UCM</div></div>
   ${tiles?`<div class="tiles">${tiles}</div>`:empty}
   <div class="hints">${hint('方向键','移动')}${hint('确认',rail?'选择':'详情')}${hint('返回',rail&&booksShown.length?'书架':category?'最近更新':'退出')}<em>${desc}</em></div>
  </div></div>`
 const navList=$('.categories')
 navList.scrollTop=scrollY
 const lock=navList.querySelector(rail?'.here':'.chosen')
 if(lock){
  const top=lock.getBoundingClientRect().top-navList.getBoundingClientRect().top
  if(top<0)navList.scrollTop+=top
  else if(top+lock.offsetHeight>navList.clientHeight-10)navList.scrollTop+=top+lock.offsetHeight-navList.clientHeight+10
 }
 scrollY=navList.scrollTop
 focusItem()
}
function shelfKey(k){
 if(k==='Escape'){
  if(rail&&booksShown.length){rail=false;menu=category;return shelf()}
  if(category)return choose(0)
  view='standby'
  setVariantLabel()
  ui.innerHTML=`<div class="standby"><h2>已返回电视桌面</h2><p>原型演示</p>${action('restart','重新打开 ucm Viewer','',true)}</div>`
  return focusItem()
 }
 if(rail){
  if(k==='ArrowUp')menu=menu===0?groups.length:menu-1
  if(k==='ArrowDown')menu=menu===groups.length?0:menu+1
  if(k==='ArrowRight'&&booksShown.length){rail=false;menu=category}
  if(k==='Enter')return menu===groups.length?openSettings(false):choose(menu)
 }else{
  if(k==='ArrowLeft'){
   if(index%5)index--
   else{rail=true;menu=category}
  }
  if(k==='ArrowRight'&&index%5<4&&index+1<booksShown.length)index++
  if(k==='ArrowDown'&&5*(Math.floor(index/5)+1)<booksShown.length)index=Math.min(index+5,booksShown.length-1)
  if(k==='ArrowUp'&&index>=5)index-=5
  if(k==='Enter')return openDetail()
 }
 shelf()
}
function openDetail(){
 book=booksShown[index]
 detailFocus=book.ok?'resume':'close'
 detail()
}
function resume(){
 const last=progress.get(book.id)
 const chapters=book.chapters
 const first=chapters.findIndex(c=>c.ok)
 if(!last)return {i:first,n:1,text:'开始阅读'}
 const {i,n}=last,c=chapters[i]
 if(n===c.pages){
  const j=chapters.findIndex((c,k)=>k>i&&c.ok)
  if(j>=0)return {i:j,n:1,text:'从'+chapters[j].name+'开始'}
  if(i===chapters.length-1)return {i:first,n:1,text:'重新阅读'}
  return {i,n,text:'等待更新 · 回到末页'}
 }
 return {i,n,text:`继续阅读 · ${book.series?c.name+' · ':''}第 ${n} 页`}
}
function detail(){
 clearNotice()
 view='detail'
 setVariantLabel()
 const d=resume(),p=progress.get(book.id)
 const button=(key,label,cls='')=>action(key,label,cls,detailFocus===key)
 const chapters=book.chapters.map((c,i)=>button('chapter:'+i,`<strong>${c.name}</strong><small>${!c.ok?'未入库':p?.i===i?'读到第 '+p.n+' 页':c.pages+' 页'}</small>`,c.ok?'':'unavailable')).join('')
 ui.innerHTML=`<div class="detail screen">
 <div class="top">${groups[category]}　/　${book.series?'系列':'单本'}详情</div>
 <div class="detailBody">
 ${button('cover',cover(book,false),'heroCover')}
 <section>
 <div class="eyebrow">${book.series?'系列':'单本'}　·　${!book.ok?'未入库':book.chapters.some(c=>!c.ok)?'部分未入库':'已入库'}</div>
 <h1>${book.title}</h1><div class="meta">${book.author}　·　${book.groups.map(g=>groups[g]).join('、')}</div>
 <div class="commands">${book.ok?button('resume',icon('book')+d.text):'<button disabled>未入库，暂不可读</button>'+button('close','返回书架')}</div>
 ${book.series?`<h2>章节</h2><div class="chapters">${chapters}</div>`:''}
 </section></div>
 <div class="hints">${hint('方向键','移动')}${hint('确认','选择')}${hint('返回','原书架')}<em>${detailFocus==='cover'?'从头阅读':detailFocus.startsWith('chapter:')?'从所选章节首页开始':''}</em></div>
 </div>`
 focusItem()
}
function detailKey(k){
 const pos=+detailFocus.split(':')[1],list=book.chapters
 if(k==='Escape'||(k==='Enter'&&detailFocus==='close'))return shelf()
 if(k==='Enter'){
  if(detailFocus==='cover'||detailFocus==='resume'&&!progress.has(book.id))return startReading(list.findIndex(c=>c.ok),1)
  if(detailFocus==='resume'){const d=resume();return startReading(d.i,d.n)}
  return startReading(pos,1)
 }
 if(!book.ok)return
 if(detailFocus==='cover'){
  if(k==='ArrowRight')detailFocus='resume'
 }else if(detailFocus==='resume'){
  if(k==='ArrowLeft')detailFocus='cover'
  if(k==='ArrowDown'&&book.series)detailFocus='chapter:0'
 }else{
  if(k==='ArrowUp')detailFocus=pos<3?'resume':'chapter:'+(pos-3)
  if(k==='ArrowDown'&&pos+3<list.length)detailFocus='chapter:'+(pos+3)
  if(k==='ArrowRight'&&pos%3<2&&pos+1<list.length)detailFocus='chapter:'+(pos+1)
  if(k==='ArrowLeft')detailFocus=pos%3?'chapter:'+(pos-1):'cover'
 }
 detail()
}
function clickAction(id){
 const [act,n]=id.split(':')
 if(view==='reader')return readerAction(id)
 if(act==='restart')return choose(0)
 if(act==='settings'){rail=true;menu=groups.length;return openSettings(false)}
 if(act==='menu')return choose(+n)
 if(act==='card'){rail=false;index=+n;return openDetail()}
 if(view==='detail'){if(!book.ok&&id==='cover')return notify('未入库，暂不可读');detailFocus=id;detailKey('Enter')}
}
ui.addEventListener('click',e=>{
 const button=e.target.closest('[data-action]')
 if(button)clickAction(button.dataset.action)
})
function key(k){
 if(view==='demo')return frame.key(k)
 if(view==='reader')return readerKey(k)
 if(view==='detail')return detailKey(k)
 if(view==='standby'){if(k==='Enter')choose(0);return}
 shelfKey(k)
}
document.addEventListener('keydown',e=>{
 if(e.altKey||e.ctrlKey||e.metaKey||e.target.closest('input,textarea,[contenteditable]'))return
 const k=e.key==='Backspace'?'Escape':e.key
 if(!['ArrowUp','ArrowDown','ArrowLeft','ArrowRight','Enter','Escape'].includes(k))return
 e.preventDefault()
 if(e.repeat&&(k==='Enter'||k==='Escape'||view==='reader'&&!canRepeatPan(k)))return
 if(compare.contains(e.target)){
  if(k==='ArrowLeft'||k==='ArrowRight')return cycleMode(k==='ArrowLeft'?-1:1)
  if(k==='Enter')return e.target.click()
  focusItem()
  return
 }
 key(k)
})
$('#before').onclick=()=>cycleMode(-1)
$('#after').onclick=()=>cycleMode(1)
$('#variant').onclick=()=>{
 if(view==='shelf'){choose(0);openDetail();startReading(0,1)}
 else if(view==='detail')cycleMode(1)
 else if(view==='reader')cycleMode(1)
}
$('#box').onclick=()=>{if(view==='shelf'||view==='standby')openSettings(true)}
compare.hidden=query.has('clean')||!['127.0.0.1','localhost','[::1]'].includes(location.hostname)
choose(0)
setVariantLabel()
if(query.has('box'))openSettings(true)
else if(query.has('read')){openDetail();startReading(0,1)}
