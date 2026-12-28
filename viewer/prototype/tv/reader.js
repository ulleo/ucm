const variants={A:'整页',B:'适宽',C:'自由放大'}
let modeKey=new URL(location.href).searchParams.get('variant')
if(!Object.hasOwn(variants,modeKey))modeKey='A'
let reading,failedOnce=false,delayTimer
function setVariantLabel(){
 $('#variant').textContent=`${modeKey} · ${variants[modeKey]}${view==='shelf'?' 试读':''}`
 $('#variant').title=view==='shelf'?'打开《四季》试读':'切换阅读方式'
 $('#box').disabled=!['standby','shelf'].includes(view)
 compare.querySelectorAll('button:not(#box)').forEach(btn=>btn.disabled=['demo','standby'].includes(view))
}
function cycleMode(d){
 const keys=Object.keys(variants)
 changeMode(keys[(keys.indexOf(modeKey)+d+3)%3])
}
function changeMode(id){
 clearNotice()
 modeKey=id
 const u=new URL(location.href)
 u.searchParams.set('variant',id)
 history.replaceState({},'',u)
 setVariantLabel()
 if(view==='reader'&&!reading.failed){
  reading.x=reading.y=0
  reading.panel=false
  renderPage()
 }else focusItem()
}
function startReading(i,n,backwards=false){
 if(!book.chapters[i]?.ok)return notify('未入库，暂不可读')
 view='reader'
 const fail=book.id===1&&n===2&&!failedOnce
 if(fail)failedOnce=true
 reading={i,n,x:0,y:0,failed:fail,panel:false,control:0,wide:n%3===2}
 setVariantLabel()
 renderPage(backwards)
}
function adjacent(dir,select=false){
 const {i,n}=reading,list=book.chapters
 if(!select&&n+dir>=1&&n+dir<=list[i].pages)return [i,n+dir]
 for(let j=i+dir;list[j];j+=dir){
  if(list[j].ok)return [j,dir>0||select?1:list[j].pages]
 }
}
function advance(d,select=false){
 clearNotice()
 const next=adjacent(d,select)
 if(!next)return notify(d<0?'已经是开头了':'已到最后')
 if(next[0]!==reading.i)notify(book.chapters[next[0]].name)
 startReading(...next,d<0&&!select)
}
// 虚构的分镜，用已有的示例图和短对白比较远距离阅读。
function story(){
 const {i,n,wide}=reading
 const seed=(book.id+i+n-1)%14
 if(wide)return '<div class="spread"><span>远处传来了列车的声音。</span></div>'
 const frame=(id,words)=>`<div class="still">${id<0?'<div class="spread"></div>':pic(id)}<span>${words}</span></div>`
 const lines=[
  ['樱花开了。','今天也要走那条路吗？','走吧，去看海。'],
  ['风越来越大了。','要下雨了吗？','先到车站避一避。'],
  ['到站了。','慢一点！','我还记得这条街。']
 ][(n+i-1)%3]
 return `<div class="comic">${frame(seed,lines[0])}${frame((seed+1)%14,lines[1])}${frame(-1,lines[2])}</div>`
}
function renderPage(backwards=false){
 const r=reading,c=book.chapters[r.i]
 clearTimeout(delayTimer)
 const title=book.title+(book.series?' · '+c.name:'')
 if(r.failed){
  ui.innerHTML=`<div class="screen error"><div class="dialog"><div class="eyebrow">${title} · 第 ${r.n} 页</div>
   <h2>这一页暂时加载失败</h2><p>可以重试，或跳过这一页。上次的进度会保留。</p>
   <div class="commands">${['重试','跳过此页','返回详情'].map((label,j)=>action('fail:'+j,label,'',r.control===j)).join('')}</div></div></div>`
  return focusItem()
 }
 const guide=modeKey==='A'?'← →　翻页':modeKey==='B'?'↑ ↓　滚动　　← →　翻页':'方向键　平移'
 ui.innerHTML=`<div class="screen reading" tabindex="-1">
  <div class="pageSheet">${story()}</div>
  <div class="reader-info ${modeKey==='A'&&!r.wide?'side':''}">
   <div class="readhead">${title}</div>
   <div class="readfoot"><span>${r.n} / ${c.pages}　·　${variants[modeKey]}</span><span>${guide}　　确认　工具　　返回　${modeKey==='A'?'详情':'整页'}</span></div>
  </div><div id="panel"></div></div>`
 $('.reading').focus({preventScroll:true})
 positionPage(backwards)
 if(modeKey!=='A'||r.wide)delayTimer=setTimeout(()=>$('.reader-info')?.classList.add('fade'),2300)
 // 只有已加载并实际展示的页才变更历史。换缩放方式不再记一次。
 if(!r.recorded){
  const assets=r.wide?['spread']:['spread',...new Set([(book.id+r.i+r.n-1)%14,(book.id+r.i+r.n)%14].map(k=>k<6?'covers':'more'))]
  Promise.all(assets.map(loadArt)).then(()=>requestAnimationFrame(()=>{
   if(view==='reader'&&reading===r&&!r.recorded){
    r.recorded=true
    progress.set(book.id,{i:r.i,n:r.n,tick:++tick})
   }
  })).catch(()=>{if(view==='reader'&&reading===r){r.failed=true;r.control=0;renderPage()}})
 }
}
const images=new Map()
function loadArt(name){
 if(!images.has(name)){
  const img=new Image()
  img.src=`art/${name}.png`
  images.set(name,img.decode().catch(err=>{images.delete(name);throw err}))
 }
 return images.get(name)
}
function positionPage(backwards=false){
 const r=reading,w=tv.clientWidth,h=tv.clientHeight,el=$('.pageSheet')
 const ratio=r.wide ? 0.5 : 1.5
 const width=modeKey==='A'?Math.min(w,h/ratio):modeKey==='B'?w:w*1.38
 const height=width*ratio
 r.maxX=Math.max(0,width-w)
 r.maxY=Math.max(0,height-h)
 if(backwards)r.y=r.maxY
 r.x=Math.max(0,Math.min(r.maxX,r.x))
 r.y=Math.max(0,Math.min(r.maxY,r.y))
 el.style.cssText=`width:${width}px;height:${height}px;left:${Math.max(0,(w-width)/2)}px;top:${Math.max(0,(h-height)/2)}px;transform:translate(${-r.x}px,${-r.y}px)`
}
function pan(k){
 const r=reading,oldX=r.x,oldY=r.y
 if(k==='ArrowUp')r.y-=tv.clientHeight*.78
 if(k==='ArrowDown')r.y+=tv.clientHeight*.78
 if(k==='ArrowLeft')r.x-=tv.clientWidth*.6
 if(k==='ArrowRight')r.x+=tv.clientWidth*.6
 $('.pageSheet').classList.add('moving')
 positionPage()
 if(oldX===r.x&&oldY===r.y)notify(modeKey==='C'?'已到边缘，按确认选择翻页':'已到边缘，按左右键翻页')
}
function controls(){
 const choices=[['A','整页'],['B','适宽'],['C','自由放大'],['prev','上一页'],['next','下一页']]
 if(book.series)choices.push(['before','上一章'],['after','下一章'])
 choices.push(['exit','回详情'])
 return choices
}
function showPanel(){
 clearNotice()
 $('.reader-info').classList.add('fade')
 const r=reading
 r.panel=true
 const text=modeKey==='A'?'左右键翻页，上下键可快速放大。':modeKey==='B'?'上下键滚动，左右键翻页。':'方向键只平移，翻页请在这里选择。'
 $('#panel').innerHTML=`<div class="read-panel"><div class="modeHint">${text}　　${r.n} / ${book.chapters[r.i].pages}</div><div class="commands">${controls().map(([id,label],j)=>action(id,label,id===modeKey?'enabled':'',j===r.control)).join('')}</div></div>`
 focusItem()
}
function closePanel(){
 clearNotice()
 if(modeKey==='A'&&!reading.wide)$('.reader-info').classList.remove('fade')
 reading.panel=false
 $('#panel').innerHTML=''
 $('.reading').focus({preventScroll:true})
}
function readerAction(id){
 if(id==='exit'||id==='fail:2')return detail()
 if(id==='fail:0'){reading.failed=false;reading.control=0;return renderPage()}
 if(id==='fail:1'||id==='next')return advance(1)
 if(id==='prev')return advance(-1)
 if(id==='before')return advance(-1,true)
 if(id==='after')return advance(1,true)
 if(Object.hasOwn(variants,id))return changeMode(id)
}
function canRepeatPan(k){
 return !reading.failed&&!reading.panel&&(modeKey==='C'||modeKey==='B'&&['ArrowUp','ArrowDown'].includes(k))
}
function readerKey(k){
 const r=reading
 if(r.failed||r.panel){
  if(k==='Escape')return r.failed?detail():closePanel()
  if(k==='Enter')return readerAction(r.failed?'fail:'+r.control:controls()[r.control][0])
  const delta=k==='ArrowLeft'?-1:k==='ArrowRight'?1:0
  r.control=Math.max(0,Math.min(r.failed?2:controls().length-1,r.control+delta))
  return r.failed?renderPage():showPanel()
 }
 if(k==='Escape')return modeKey==='A'?detail():changeMode('A')
 if(k==='Enter'){
  r.control=modeKey==='C'?4:modeKey==='A'?1:0
  return showPanel()
 }
 if(canRepeatPan(k))return pan(k)
 if(k==='ArrowLeft'||k==='ArrowRight')return advance(k==='ArrowLeft'?-1:1)
 if(k==='ArrowUp'||k==='ArrowDown')return changeMode('B')
}
window.addEventListener('resize',()=>{if(view==='reader'&&!reading.failed)positionPage()})
