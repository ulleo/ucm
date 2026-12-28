// ucm Viewer 手机端交互原型。所有漫画和分组均为示例，仅内存中保存进度。
const $ = s => document.querySelector(s)
const phone=$('#phone'), screenEl=$('#screen'), over=$('#overlay'), bar=$('#compare')
const paths={
 settings:'M3 7h4m4 0h10M3 17h10m4 0h4M11 7a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 17a2 2 0 1 1-4 0 2 2 0 1 1 4 0',
 down:'m6 9 6 6 6-6',
 menu:'M3 6h18M3 12h18M3 18h18',
 book:'M12 6Q8 3 2 5v14q6-2 10 1 4-3 10-1V5q-6-2-10 1v14',
 wall:'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
 list:'M8 5h13M8 12h13M8 19h13M3 5h.3M3 12h.3M3 19h.3',
 dense:'M3 3h4v7H3zM10 3h4v7h-4zM17 3h4v7h-4zM3 14h4v7H3zM10 14h4v7h-4zM17 14h4v7h-4z',
 back:'M20 12H4m7-7-7 7 7 7',prev:'m15 6-6 6 6 6',next:'m9 6 6 6-6 6',close:'m6 6 12 12M6 18 18 6',
 check:'m4 12 5 5L20 6',refresh:'M20 10a8.3 8.3 0 1 0-.8 6M20 4v6h-6',
 history:'M3 11a9 9 0 1 1 2 7M3 5v6h6m3-4v5l3 2',
 folder:'M3 5a1 1 0 0 1 1-1h5l2.5 3H20a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z',
 zoom:'M16 16l5 5M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 1 1 15 0M7 10.5h7m-3.5-3.5v7',
 reset:'M4 9V4h5m6 0h5v5M4 15v5h5m6 0h5v-5',
 clock:'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M12 7v5l3 2',
 help:'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M9 9a3 3 0 1 1 4 3q-1 .4-1 2M12 17h.1',
}
const icon=name=>'<svg viewBox="0 0 24 24" fill="none" aria-hidden="true" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="'+paths[name]+'"/></svg>'
const btn=(action,glyph,label,cls='')=>'<button class="icon '+cls+'" aria-label="'+label+'" title="'+label+'" data-act="'+action+'">'+icon(glyph)+'</button>'
const modes={A:'三列漫画墙',B:'列表',C:'双列大图'}
const query=new URL(location.href).searchParams
const groups=['最近更新','最近阅读','甲','乙','多作者','十二月的蓝色邮局与海岸线联合创作社','山田晴','七月','南风社','午后茶会','叶子','未分组','白夜','木棉','星野工作室','森屿','青柠社','拾光','海边小屋','南街','明日绘本研究所','风铃','纸上旅行','夜行列车','空分组']
const names=['四季','雨','环轨之外','海街电车','鲸落之夜','柠檬汽水','灯塔来信','长街初雪','森林里的巨人','兜风去','风的和弦','午夜来客','追风','金鱼花火']
const authors=['林小满','水川','陆遥','悠子','今井青','和夏','灯里','钟晚','陈野','久木','西川澪','木村','阿澄','浅川']
const tags=['日常 · 治愈','都市 · 青春','科幻 · 冒险','夏日 · 日常','幻想 · 海洋','音乐 · 青春','旅行 · 海岛','古风 · 冬日','科幻 · 自然','旅行 · 日常','音乐 · 校园','都市 · 悬疑','运动 · 青春','奇幻 · 日常']
// 原型用固定尺寸的示例图模拟每册的页序。只看图片比例，不看标题或标签。
const overrides = new Map()
function samplePages(id,chapter,count) {
 const tall=id===3||(id===4&&chapter<2)
 return Array.from({length:count},(_,index)=>{
  const k=index===0?id:(id+index+chapter)%14
  const parts=tall&&index>0?[k,(k+1)%14,(k+2)%14]:
    index%3===1?[-1]:index%3===2?[k,(k+1)%14,(k+2)%14]:[k]
  return {parts,ratio:parts.reduce((s,x)=>s+(x===-1 ? 0.5 : 1.5),0)}
 })
}
function isStrip(c) {
 if(overrides.has(c.key))return overrides.get(c.key)==='vertical'
 return detectStrip(c)
}
function detectStrip(c){
 return c.images.filter(img=>img.ratio>=2.5).length>c.images.length/2
}
function sampleArt(image) {
 return image.parts.map(k=>k===-1?'<div class="pane scenery"></div>':'<div class="pane">'+pic(k)+'</div>').join('')
}
const pages=new Map()
function whenVisible(images,ready) {
 const files=new Set(images.map(x=>x===-1?'spread':x<6?'covers':'more'))
 for(const src of files)if(!pages.has(src)){
  const img=new Image()
  img.src='art/'+src+'.png'
  pages.set(src,img.decode())
 }
 Promise.all([...files].map(src=>pages.get(src))).then(()=>requestAnimationFrame(ready)).catch(()=>toast('示例页未加载，请重试'))
}
function stripView(first,start,offset) {
 const chapters=selected.chapters, token=reader
 const stage=$('.stage'), column=$('.art')
 stage.classList.add('vertical')
 let begin=first,last=first,previous=-1,next=-1
 for(let j=first-1;j>=0;j--){
  if(!chapters[j].ok)continue
  if(!isStrip(chapters[j])){previous=j;break}
  begin=j
 }
 for(let j=first+1;j<chapters.length;j++){
  if(!chapters[j].ok)continue
  if(!isStrip(chapters[j])){next=j;break}
  last=j
 }
 const backLink=previous<0?'':'<button data-act="to-'+previous+'" class="turnPrevious">← 上一章 · '+chapters[previous].label+'　从头阅读</button>'
 column.innerHTML=backLink+chapters.map((c,i)=>{
  if(i<begin||i>last||!c.ok)return ''
  return c.images.map((img,j)=>'<div class="sheetImage" data-index="'+i+'" data-number="'+(j+1)+'">'+
   (i!==begin&&!j?'<span class="cut">'+c.label+'</span>':'')+sampleArt(img)+'</div>').join('')
 }).join('')+(next<0?'':'<button data-act="to-'+next+'" class="turnNext">下一章 · '+chapters[next].label+'　左右翻页 →</button>')
 const items=[...column.querySelectorAll('.sheetImage')]
 let active, zoomed=false, tap, drag, pointer, frame, revision=0
 const slider=$('.controls input')
 function track(){
  const top=stage.scrollTop, bottom=top+stage.clientHeight
  const focus=items.find(el=>el.offsetTop+el.offsetHeight>top+1)??items.at(-1)
  const i=+focus.dataset.index, n=+focus.dataset.number,c=chapters[i]
  const fraction=Math.max(0,(top-focus.offsetTop)/focus.offsetHeight)
  const end=n===c.pages&&bottom>=focus.offsetTop+focus.offsetHeight-2
  if(active!==focus){
   $('.reader h1').textContent=heading(i)
   slider.max=c.pages
   slider.value=n
   $('#count').textContent=$('.counter').textContent=n+' / '+c.pages
   active=focus
  }
  token.i=i;token.n=n;token.offset=fraction
  const current=++revision
  cancelAnimationFrame(frame)
  frame=requestAnimationFrame(()=>{
   whenVisible(c.images[n-1].parts,()=>{
    if(current!==revision||reader!==token||active!==focus||view!=='read')return
    progress.set(c.key,{i,n,offset:fraction,end,tick:++tick})
   })
  })
 }
 function seek(i,n,f=0){
  const el=items.find(x=>+x.dataset.index===i&&+x.dataset.number===n)
  if(!el)return
  // 从后一章退回时，最后一张长图也应落在底部。
  stage.scrollTop=f==='end'?stage.scrollHeight-stage.clientHeight:el.offsetTop+f*el.offsetHeight
  track()
 }
 function zoom(){
  const middle=(stage.scrollTop+stage.clientHeight/2)/column.offsetHeight
  zoomed=!zoomed
  column.style.width=zoomed?'220%':'100%'
  stage.scrollTop=middle*column.offsetHeight-stage.clientHeight/2
  stage.scrollLeft=(column.offsetWidth-stage.clientWidth)/2
  setZoom(zoomed?2.2:1)
  track()
 }
 // 手指使用原生惯性滚动，电脑预览也支持按下鼠标拖动。
 stage.onpointerdown=e=>{
  if(e.target.closest('button')||!e.isPrimary)return
  pointer={x:e.clientX,y:e.clientY,top:stage.scrollTop,left:stage.scrollLeft}
  drag=false
  if(e.pointerType==='mouse')stage.setPointerCapture(e.pointerId)
 }
 stage.onpointermove=e=>{
  if(!pointer)return
  if(Math.hypot(pointer.x-e.clientX,pointer.y-e.clientY)>6)drag=true
  if(drag&&e.pointerType==='mouse'){
   stage.scrollTop=pointer.top+pointer.y-e.clientY
   stage.scrollLeft=pointer.left+pointer.x-e.clientX
  }
 }
 stage.onpointercancel=()=>{pointer=null}
 stage.onpointerup=e=>{
  if(!pointer||!e.isPrimary)return
  pointer=null
  if(drag)return
  if(tap){clearTimeout(tap);tap=null;zoom()}
  else tap=setTimeout(()=>{tap=null;toggleTools()},270)
 }
 stage.onscroll=track
 slider.oninput=()=>$('#count').textContent=slider.value+' / '+slider.max
 slider.onchange=()=>seek(token.i,+slider.value)
 seek(first,start,offset)
 return {zoom,reset:()=>seek(first,1),scroll:delta=>stage.scrollBy({top:delta*stage.clientHeight*.8,behavior:'smooth'}),destroy(){clearTimeout(tap);cancelAnimationFrame(frame);stage.onscroll=null}}
}

let volume=false
const books=names.map((title,id)=>{
  const series=[0,2,4,6,8,10,12].includes(id)
  const groupsOf=[[2,3],[2],[3],[4],[5],[6],[7],[8],[9],[10],[11],[12],[13],[14]][id]
  const labels=id===0?['第 1 章','第 2–3 章','第 4 章','特典']:series?['第 1 章','第 2 章','第 3 章']:['单本']
  const chapters=labels.map((label,i)=>({key:id+'-'+i,label,ok:![5,11].includes(id)&&!(id===0&&i===2),pages:id===0?[4,18,4,3][i]:6}))
  chapters.forEach((c,i)=>c.images=samplePages(id,i,c.pages))
  return {id,title,author:authors[id],series,groups:groupsOf,chapters,tags:tags[id],ok:chapters.some(c=>c.ok)}
})
// 保留多屏目录与空结果，长分组同样可选。
for(let i=15;i<groups.length-1;i++)books[(i-14)%books.length].groups.push(i)
const progress=new Map()
let mode=Object.hasOwn(modes,query.get('variant'))?query.get('variant'):'A'
let category=0, view='shelf', modal='', selected, reader, gesture, timer, tick=0, list=[], y=0, dy=0, sy=0
function latest(book){
  return book.chapters.map(c=>progress.get(c.key)).filter(Boolean).sort((a,b)=>b.tick-a.tick)[0]
}
function pic(id){
 const n=id>=6?4:3,k=id%14-(id>=6?6:0)
 return '<span class="pic '+(id>=6?'more':'')+'" style="background-position:'+ (k%n)*100/(n-1)+'% '+Math.floor(k/n)*100+'%"></span>'
}
function cover(b,badge=true){
 const tag=!b.ok?'<span class="badge dim">未入库</span>':b.series?'<span class="badge">系列</span>':''
 return '<span class="cover">'+pic(b.id)+(badge?tag:'')+'</span>'
}
function toast(text){
 const t=$('#toast')
 clearTimeout(timer); t.textContent=text;t.className='show'; timer=setTimeout(()=>t.className='',1650)
}
function reloadList(){
 list=category===0?books.slice():category===1?books.filter(latest).sort((a,b)=>latest(b).tick-latest(a).tick):books.filter(b=>b.groups.includes(category))
}
function renderSwitch(){
 bar.hidden=view!=='shelf'||!!modal||query.has('clean')||!['127.0.0.1','localhost','','[::1]'].includes(location.hostname)
 bar.innerHTML=btn('left','prev','上一种排版')+'<button class="name" data-act="layout"><small>原型</small>'+mode+' · '+modes[mode]+'</button>'+btn('right','next','下一种排版')
}
function card(b){
 const isList=mode==='B', detail='<span class="meta"><span class="tag '+(b.ok?'':'warn')+'">'+(!b.ok?'未入库':b.series?'系列':'单本')+'</span>'+b.tags+'</span>'
 return '<button class="card" data-act="book-'+b.id+'" aria-label="'+b.title+'，'+(b.series?'系列':'单本')+(b.ok?'':'，未入库')+'">'+cover(b,!isList)+'<span class="caption"><b>'+b.title+'</b><small>'+b.author+'</small>'+(isList?detail:'')+'</span>'+(isList?icon('next'):'')+'</button>'
}
function empty(){
 const history=category===1
 return '<div class="empty">'+icon(history?'history':'folder')+'<strong>'+(history?'还没有阅读记录':'这个分组里还没有漫画')+'</strong><p>'+(history?'读过的漫画会出现在这里。':'试试其他分组，或返回全部漫画。')+'</p><button data-act="cat-0">浏览最近更新</button></div>'
}
function renderShelf(){
 const filtered=category>1
 screenEl.innerHTML='<div class="view"><header class="bar">'+btn('menu','menu','打开分类')+'<h1>'+(filtered?'分组':groups[category])+'</h1>'+btn('refresh','refresh','刷新书架')+btn('layout',mode==='B'?'list':mode==='A'?'dense':'wall','切换漫画墙和列表','mode')+'</header>'+
 (filtered?'<div class="filter"><span>'+groups[category]+'</span><button data-act="cat-0">'+icon('close')+'清除筛选</button></div>':'')+
 '<div class="scroll shelf">'+(list.length?'<div class="'+({A:'wall',B:'list',C:'large'})[mode]+'">'+list.map(card).join('')+'</div>':empty())+'</div></div>'
 $('.shelf').scrollTop=y
 renderSwitch()
}
function switchMode(next){
 const shelf=$('.shelf')
 if(!shelf)return
 const top=shelf.getBoundingClientRect().top
 const first=[...shelf.querySelectorAll('.card')].find(x=>x.getBoundingClientRect().bottom>top+12)
 const offset=first?Math.max(0,top-first.getBoundingClientRect().top)/first.offsetHeight:0
 mode=next
 const url=new URL(location.href);url.searchParams.set('variant',mode)
 history.replaceState(history.state,'',url)
 renderShelf()
 if(first&&y>6){
  const anchor=$('[data-act="'+first.dataset.act+'"]'),sc=$('.shelf')
  sc.scrollTop+=anchor.getBoundingClientRect().top-sc.getBoundingClientRect().top+offset*anchor.offsetHeight
  y=sc.scrollTop
 }
}
function choice(i,name,active,act){
 return '<button class="choice '+(active?'active':'')+'" data-act="'+act+'" '+(active?'aria-current="true"':'')+'>'+icon(i)+'<span>'+name+'</span>'+(active?icon('check'):'')+'</button>'
}
function renderOverlay(){
 let html=''
 if(modal==='menu'){
  const item=(g,i)=>choice(i===0?'clock':i===1?'history':'folder',g,i===category,'cat-'+i)
  html='<nav class="drawer"><div class="brand">'+icon('book')+'<span>ucm Viewer</span>'+btn('back','close','关闭分类')+'</div>'+groups.slice(0,2).map(item).join('')+'<h2>作者与社团</h2><div class="scroll">'+groups.slice(2).map((g,i)=>item(g,i+2)).join('')+'</div></nav>'
 }else if(modal==='layout'){
  html='<div class="sheet"><h2>书架排版</h2>'+['A','C','B'].map(k=>choice({A:'dense',B:'list',C:'wall'}[k],modes[k],k===mode,'mode-'+k)).join('')+'</div>'
 }else if(modal==='directions'){
  const c=selected.chapters[reader.i],pref=overrides.get(c.key)
  html='<div class="sheet"><div class="sheetTitle"><h2>阅读设置</h2>'+btn('back','close','关闭设置')+'</div>'+
   '<h3>本册阅读方式</h3>'+choice('book','自动识别 · '+(detectStrip(c)?'上下连读':'左右翻页'),!pref,'select-auto')+
   choice('next','左右翻页',pref==='horizontal','select-horizontal')+choice('down','上下连读',pref==='vertical','select-vertical')+
   '<h3 class="globalTitle">全局设置</h3><button class="volume" role="switch" aria-checked="'+volume+'" data-act="volume">音量键翻页<span></span></button>'+
   '<p>适用于本机所有漫画。音量加翻上一页或上滚，音量减翻下一页或下滚。离开阅读后恢复调音量。原型用 ↑ 和 ↓ 模拟。</p></div>'
 }else if(modal==='help'){
  html='<div class="sheet"><h2>阅读操作</h2><p>左右翻页时，拖动可看相邻页，轻点左侧或右侧立即换页。轻点中间显示或收起工具栏，双击中间放大或还原。放大后拖动只移动图片。</p><p>条漫可上下连续滑动。点底部阅读方式可切换模式，音量键翻页在右上角「阅读设置」中开启，对所有漫画生效。</p><button class="primary" data-act="back">知道了</button></div>'
 }
 over.innerHTML=html?'<div class="layer"><button class="shade" data-act="back" aria-label="关闭"></button>'+html+'</div>':''
 if(modal==='menu')$('.drawer .scroll').scrollTop=sy
 screenEl.inert=!!modal
 renderSwitch()
}
function resume(b){
 const p=latest(b), l=b.chapters
 const first=l.findIndex(c=>c.ok)
 if(first<0)return {note:'未入库，暂不可读',i:-1}
 if(!p)return {i:first}
 const next=l.findIndex((c,k)=>k>p.i&&c.ok), current=l[p.i]
 if(p.end&&p.i===l.length-1)return {note:'已读完 · 从头开始',i:first}
 if((!current.ok||p.end)&&next>=0)return {note:'从'+l[next].label+'开始',i:next}
 if(!current.ok)return {note:'未入库，暂不可读',i:-1}
 return {note:p.end?'等待更新 · 回到末页':(b.series?current.label+' · ':'')+'第 '+p.n+' 页',i:p.i,n:p.n,offset:p.offset}
}
function actions(b,d){
 if(!latest(b))return '<button class="primary" data-act="first" '+(b.ok?'':'disabled')+'>'+icon('book')+(b.ok?'开始阅读':'未入库，暂不可读')+'</button>'
 return '<div class="actions"><button class="primary secondary" data-act="first" '+(b.ok?'':'disabled')+'>从头阅读</button>'+
 '<button class="primary resume" data-act="resume" '+(d.i<0?'disabled':'')+'>'+icon('book')+'<span>继续阅读<small>'+d.note+'</small></span></button></div>'
}
function renderDetail(){
 const b=selected, dest=resume(b), p=latest(b)
 const rows=b.chapters.map((c,i)=>{
  const seen=progress.has(c.key)?'<span class="tag seen">已读</span>':''
  const last=p?.i===i?'<small>上次阅读 · 第 '+p.n+' 页</small>':''
  const status=c.ok?icon('next'):'<span class="tag warn">未入库</span>'
  return '<button class="chapter '+(last?'selected':'')+'" data-act="read-'+i+'" '+(c.ok?'':'disabled')+'>'+
    cover(b,false)+'<span class="chapterInfo"><b>'+c.label+'</b>'+last+'</span>'+seen+status+'</button>'
 }).join('')
 screenEl.innerHTML='<div class="view"><header class="bar">'+btn('back','back','返回书架')+'<h1 class="small">'+(b.series?'系列':'漫画')+'详情</h1></header><div class="scroll detail">'+
 '<div class="summary"><button data-act="first" aria-label="点封面从头阅读" '+(b.ok?'':'disabled')+'>'+cover(b,false)+'</button><div><span class="tag '+(b.ok?'':'warn')+'">'+(b.ok?b.series?'系列':'单本':'未入库')+'</span><h2>'+b.title+'</h2><p class="by">'+b.author+'</p><small>'+b.tags+'</small></div></div>'+
 actions(b,dest)+
 (b.series?'<h3>章节</h3>'+rows:'')+
 '<h3>漫画资料</h3><dl><div class="info"><dt>分组</dt><dd>'+b.groups.map(g=>groups[g]).join('、')+'</dd></div><div class="info"><dt>状态</dt><dd>'+(b.chapters.every(c=>c.ok)?'已入库':b.ok?'部分未入库':'未入库')+'</dd></div></dl></div></div>'
 $('.detail').scrollTop=dy
 renderSwitch()
}
function target(d){
 const {i,n}=reader, l=selected.chapters
 if(n+d>=1&&n+d<=l[i].pages)return [i,n+d]
 // 相邻页预览、点按、横划和音量键使用同一套跨章页序。
 for(let j=i+d;l[j];j+=d){
  if(!l[j].ok)continue
  if(d>0)return [j,1]
  return [j,l[j].pages,isStrip(l[j])?'end':0]
 }
}
function step(d){
 const t=target(d)
 if(!t)return toast(d===1?'已到最后一页':'已到第一页')
 if(t[0]!==reader.i)toast(selected.chapters[t[0]].label)
 drawPage(...t)
}
function heading(i){
 const b=selected
 return b.title+(b.series?' · '+b.chapters[i].label:'')
}
function toggleTools(){reader.hide=$('.reader').classList.toggle('hidden')}
function setZoom(scale){
 const control=$('[data-act=zoom]')
 const label=scale>1?'还原大小':'放大阅读'
 control.title=label
 control.setAttribute('aria-label',label)
 control.innerHTML=icon(scale>1?'reset':'zoom')
}
function drawPage(i,n=1,offset=0){
 gesture?.destroy()
 const c=selected.chapters[i],vertical=isStrip(c),hide=reader?.hide??false
 const token=reader={i,n,offset,hide}
 const modeLabel=vertical?'上下连读':'左右翻页'
 screenEl.innerHTML='<div class="reader '+(hide?'hidden':'')+'"><div class="stage" aria-label="漫画正文"></div>'+
 '<header class="tools bar">'+btn('back','back','返回详情')+'<h1>'+heading(i)+'</h1>'+btn('help','help','阅读操作')+btn('zoom','zoom','放大阅读')+btn('readingMode','settings','阅读设置')+'</header>'+
 '<footer class="tools controls"><div class="label"><button class="readMode" data-act="readingMode">'+modeLabel+icon('down')+'</button><span id="count">'+n+' / '+c.pages+'</span></div><div><input type="range" aria-label="跳转到第几页" min="1" max="'+c.pages+'" value="'+n+'"></div></footer><div class="counter">'+n+' / '+c.pages+'</div></div>'
 const stage=$('.stage')
 renderSwitch()
 if(vertical){
  stage.innerHTML='<div class="art"></div>'
  gesture=stripView(i,n,offset)
  return
 }
 // 只铺当前和相邻的两个视口。相邻图随手指进入，松手确定落页后再记进度。
 const width=stage.clientWidth,height=stage.clientHeight
 stage.innerHTML=[-1,0,1].map(d=>{
  const t=target(d)
  if(!t)return ''
  const image=selected.chapters[t[0]].images[t[1]-1]
  const fitted=Math.min(width,height/image.ratio)
  return '<div class="leaf" data-d="'+d+'"><div class="art" style="width:'+fitted+'px">'+sampleArt(image)+'</div></div>'
 }).join('')
 const slider=$('.controls input')
 slider.oninput=()=>$('#count').textContent=slider.value+' / '+c.pages
 slider.onchange=()=>drawPage(i,+slider.value)
 gesture=window.bindPageGestures(stage,$('.leaf[data-d="0"] .art'),{step,toggle:toggleTools,onZoom:setZoom})
 whenVisible(c.images[n-1].parts,()=>{
  if(token===reader&&view==='read')progress.set(c.key,{i,n,end:n===c.pages,tick:++tick})
 })
}
function push(){history.pushState({phone:true},'')}
function showOverlay(name){modal=name;push();renderOverlay()}
function toBook(id){
 y=$('.shelf').scrollTop;selected=books[id];dy=0;view='detail';push();renderDetail()
}
function openPage(i,n=1,offset=0){
 if(!selected.chapters[i]?.ok)return
 dy=$('.detail').scrollTop;view='read';push();drawPage(i,n,offset)
}
let afterClose
function back(done){if(view==='shelf'&&!modal)return;afterClose=done;history.back()}
addEventListener('popstate',()=>{
 const done=afterClose;afterClose=null
 if(modal){if(modal==='menu')sy=$('.drawer .scroll').scrollTop;modal='';renderOverlay()}
 else if(view==='read'){gesture?.destroy();reader=null;view='detail';renderDetail()}
 else if(view==='detail'){view='shelf';renderShelf()}
 done?.()
})
function changeGroup(i){
 category=i;y=0;reloadList();renderShelf()
}
function cycle(dir){
 const keys=Object.keys(modes);switchMode(keys[(keys.indexOf(mode)+dir+3)%3])
}
function act(action){
 const [k,id]=action.split('-')
 switch(k){
  case 'cat':return modal?back(()=>changeGroup(+id)):changeGroup(+id)
  case 'menu':case 'layout':case 'help':return showOverlay(k)
  case 'mode':return back(()=>switchMode(id))
  case 'left':case 'right':return cycle(k==='left'?-1:1)
  case 'back':return back()
  case 'book':return toBook(+id)
  case 'refresh':changeGroup(category);return toast('已刷新')
  case 'first':return openPage(selected.chapters.findIndex(c=>c.ok))
  case 'resume':{const d=resume(selected);return openPage(d.i,d.n,d.offset)}
  case 'read':return openPage(+id)
  case 'to':return drawPage(+id)
  case 'volume':
   volume=!volume
   $('.volume').setAttribute('aria-checked',String(volume))
   return
  case 'readingMode':return showOverlay('directions')
  case 'select':return back(()=>{
   const c=selected.chapters[reader.i]
   if(id==='auto')overrides.delete(c.key);else overrides.set(c.key,id)
   drawPage(reader.i,reader.n,reader.offset)
  })
  case 'zoom':return gesture?.zoom()
 }
}
document.addEventListener('click',e=>{
 const b=e.target.closest('button[data-act]')
 if(b&&!b.disabled)act(b.dataset.act)
})
document.addEventListener('keydown',e=>{
 if(e.key==='Escape')return back()
 if(view==='read'&&!modal&&volume&&!e.metaKey&&!e.altKey&&!e.ctrlKey){
  // 网页仅模拟实体键。没有开启时，事件完全交给浏览器及系统。
  const key={ArrowUp:-1,ArrowDown:1,AudioVolumeUp:-1,AudioVolumeDown:1}[e.key]
  if(key){
   e.preventDefault()
   if(!e.repeat)gesture.scroll?gesture.scroll(key):step(key)
   return
  }
 }
 if(e.target.matches('input,textarea,[contenteditable]'))return
 const dir=e.key==='ArrowLeft'?-1:e.key==='ArrowRight'?1:0
 if(dir&&!modal){if(view==='shelf')cycle(dir);if(view==='read'&&!gesture.scroll)step(dir)}
})
phone.addEventListener('scroll',e=>{if(e.target.matches('.shelf'))y=e.target.scrollTop},true)
let start,block=false
phone.addEventListener('pointerdown',e=>{
 if(!e.isPrimary||view==='read'||(modal&&modal!=='menu'))return
 start={x:e.clientX-phone.getBoundingClientRect().left,y:e.clientY,id:e.pointerId}
})
phone.addEventListener('pointerup',e=>{
 if(!start||start.id!==e.pointerId||view==='read')return
 const dx=e.clientX-phone.getBoundingClientRect().left-start.x,dy=e.clientY-start.y
 const edge=start.x<48; start=null
 if(Math.abs(dx)<48||Math.abs(dx)<Math.abs(dy)*1.4)return
 if(modal==='menu'&&dx<0)back()
 else if(!modal&&view==='shelf'&&edge&&dx>0)showOverlay('menu')
 else if(!modal&&view==='detail'&&edge&&dx>0)back()
 else return
 block=true;setTimeout(()=>block=false,400)
})
phone.addEventListener('pointercancel',()=>start=null)
phone.addEventListener('click',e=>{if(block){e.stopPropagation();e.preventDefault();block=false}},true)
let resizeTimer,oldSize=[phone.offsetWidth,phone.offsetHeight].join('/')
addEventListener('resize',()=>{
 clearTimeout(resizeTimer)
 resizeTimer=setTimeout(()=>{
  const size=[phone.offsetWidth,phone.offsetHeight].join('/')
  if(view==='read'&&oldSize!==size)drawPage(reader.i,reader.n,reader.offset)
  oldSize=size
 },180)
})
document.addEventListener('visibilitychange',()=>{if(!document.hidden&&view==='shelf'&&!modal){reloadList();renderShelf()}})
reloadList();renderShelf()
