const variants={A:'整页',B:'适宽'}
let modeKey=new URL(location.href).searchParams.get('variant')
if(!Object.hasOwn(variants,modeKey))modeKey='A'
let reading,failedOnce=false,delayTimer
function setVariantLabel(){
 $('#variant').textContent=`${modeKey} · ${variants[modeKey]}${view==='shelf'?' 试读':''}`
 $('#variant').title=view==='shelf'?'打开《四季》试读':'切换阅读方式'
 $('#box').disabled=!['standby','shelf'].includes(view)
 compare.querySelectorAll('button:not(#box)').forEach(btn=>btn.disabled=['demo','standby'].includes(view))
}
function cycleMode(){
 changeMode(modeKey==='A'?'B':'A',true)
}
function changeMode(id,compareOnly=false){
 clearNotice()
 modeKey=id
 if(compareOnly){
  const u=new URL(location.href)
  u.searchParams.set('variant',id)
  history.replaceState({},'',u)
 }
 setVariantLabel()
 if(view==='reader'&&!reading.failed){
  reading.y=reading.offset=0
  reading.panel=false
  renderPage()
 }else focusItem()
}
function startReading(i,n,backwards=false,offset=0,preview=false){
 const chapter=book.chapters[i]
 if(!chapter?.ok)return notify('未入库，暂不可读')
 if(!preview&&(view!=='reader'||reading.strip!==chapter.strip))modeKey=chapter.strip?'B':'A'
 view='reader'
 const fail=book.id===1&&n===2&&!failedOnce
 if(fail)failedOnce=true
 reading={i,n,revision:0,y:0,offset,failed:fail,panel:false,control:0,strip:chapter.strip,wide:chapter.ratios[n-1]===.5}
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
 r.frames=null
 const content=r.strip?(modeKey==='B'?stripColumn():stripArt(r.i,r.n)):story()
 const guide=modeKey==='A'?'↑ ← 上一页　↓ → 下一页':r.strip?'↑ ← 上滚　↓ → 下滚':'上下滚动　左右翻页'
 ui.innerHTML=`<div class="screen reading" tabindex="-1">
  <div class="pageSheet">${content}</div>
  <div class="reader-info ${modeKey==='A'&&!r.wide?'side':''}">
   <div class="readhead">${title}</div>
   <div class="readfoot"><span>${r.n} / ${c.pages}　·　${variants[modeKey]}</span><span>${guide}　　确认 / ☰　工具　　返回　详情</span></div>
  </div><div id="panel"></div></div>`
 $('.reading').focus({preventScroll:true})
 positionPage(backwards)
 if(modeKey!=='A'||r.wide)delayTimer=setTimeout(()=>$('.reader-info')?.classList.add('fade'),2300)
 remember()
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
function stripArt(i,n){
 const count=book.chapters[i].ratios[n-1]/1.5
 return Array.from({length:count},(_,k)=>`<div class="stripFrame">${pic((book.id+3*(n-1)+i+4*k)%14)}</div>`).join('')
}
// 相邻的可读条漫共享一条连续画面，图内偏移用相对高度表示。
function stripColumn(){
 const r=reading,chapters=book.chapters
 let begin=r.i,total=0
 for(let i=begin-1;i>=0;i--){
  if(!chapters[i].ok)continue
  if(!chapters[i].strip)break
  begin=i
 }
 r.frames=[]
 for(let i=begin;i<chapters.length;i++){
  const c=chapters[i]
  if(!c.ok)continue
  if(!c.strip)break
  c.ratios.forEach((height,j)=>{
   r.frames.push({i,n:j+1,start:total,height})
   total+=height
  })
 }
 r.total=total
 return r.frames.map(({i,n})=>`<div class="stripPart">${n===1&&i!==begin?`<b>${chapters[i].name}</b>`:''}${stripArt(i,n)}</div>`).join('')
}
function remember(){
 const r=reading,c=book.chapters[r.i],w=tv.clientWidth,h=tv.clientHeight
 const last=r.frames?.find(f=>f.i===r.i&&f.n===c.pages)
 const end=r.n===c.pages&&(last?r.y+h>=(last.start+last.height)*w-1:r.y>=r.maxY-1)
 const token=++r.revision
 const assets=r.strip?['covers','more']:r.wide?['spread']:['spread',...new Set([(book.id+r.i+r.n-1)%14,(book.id+r.i+r.n)%14].map(k=>k<6?'covers':'more'))]
 Promise.all(assets.map(loadArt)).then(()=>requestAnimationFrame(()=>{
  if(view==='reader'&&reading===r&&r.revision===token){
   progress.set(c,{i:r.i,n:r.n,offset:r.offset,end,tick:++tick})
  }
 })).catch(()=>{if(view==='reader'&&reading===r){r.failed=true;r.control=0;renderPage()}})
}
function positionPage(backwards=false){
 const r=reading,w=tv.clientWidth,h=tv.clientHeight,el=$('.pageSheet')
 const ratio=r.frames?r.total:book.chapters[r.i].ratios[r.n-1]
 const width=modeKey==='A'?Math.min(w,h/ratio):w
 const height=width*ratio
 r.maxY=Math.max(0,height-h)
 const page=r.frames?.find(f=>f.i===r.i&&f.n===r.n)
 const top=page?page.start*width:0,part=page?page.height*width:height
 r.y=Math.max(0,Math.min(r.maxY,backwards?top+part-h:top+r.offset*part))
 el.style.cssText=`width:${width}px;height:${height}px;left:${Math.max(0,(w-width)/2)}px;top:${Math.max(0,(h-height)/2)}px;transform:translateY(${-r.y}px)`
 r.offset=Math.max(0,(r.y-top)/part)
}
function pan(k){
 const r=reading,d=k==='ArrowUp'||k==='ArrowLeft'?-1:1
 const w=tv.clientWidth,h=tv.clientHeight
 const nextY=Math.min(r.maxY,Math.max(0,r.y+d*h*.8))
 if(Math.abs(nextY-r.y)<1)return advance(d)
 r.y=nextY
 const page=r.frames?.find(f=>(f.start+f.height)*w>r.y+1)
 if(page){
  if(r.i!==page.i)notify(book.chapters[page.i].name)
  r.i=page.i
  r.n=page.n
  r.offset=Math.max(0,(r.y/w-page.start)/page.height)
  const c=book.chapters[r.i]
  $('.readhead').textContent=book.title+(book.series?' · '+c.name:'')
  $('.readfoot span').textContent=`${r.n} / ${c.pages}　·　适宽`
 }else r.offset=r.y/(r.maxY+h)
 const sheet=$('.pageSheet')
 sheet.classList.add('moving')
 sheet.style.transform=`translateY(${-r.y}px)`
 remember()
}
function scrollKey(k){
 return modeKey==='B'&&(reading.strip||k==='ArrowUp'||k==='ArrowDown')
}
function canRepeatPan(k){
 const r=reading
 if(r.failed||r.panel||!scrollKey(k))return false
 // 长按可滚到图片边缘，但必须再按一次才翻到另一页。
 return k==='ArrowUp'||k==='ArrowLeft'?r.y>=1:r.y<r.maxY-1
}
function controls(){
 const choices=[['A','整页'],['B','适宽'],['prev','上一页'],['next','下一页']]
 if(book.series)choices.push(['before','上一章'],['after','下一章'])
 choices.push(['exit','回详情'])
 return choices
}
function showPanel(){
 clearNotice()
 $('.reader-info').classList.add('fade')
 const r=reading
 r.panel=true
 const text=modeKey==='A'?'上或左翻上一页，下或右翻下一页。':r.strip?'上或左向上滚，下或右向下滚。':'上下分屏，到边缘再按一次换页。左右直接翻页。'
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
function readerKey(k){
 const r=reading
 if(r.failed||r.panel){
  if(k==='Escape')return r.failed?detail():closePanel()
  if(k==='Enter')return readerAction(r.failed?'fail:'+r.control:controls()[r.control][0])
  const delta=k==='ArrowLeft'?-1:k==='ArrowRight'?1:0
  r.control=Math.max(0,Math.min(r.failed?2:controls().length-1,r.control+delta))
  return r.failed?renderPage():showPanel()
 }
 if(k==='Escape')return detail()
 if(k==='Enter'){
  r.control=modeKey==='A'?1:0
  return showPanel()
 }
 if(scrollKey(k))return pan(k)
 advance(k==='ArrowLeft'||k==='ArrowUp'?-1:1)
}
window.addEventListener('resize',()=>{if(view==='reader'&&!reading.failed)positionPage()})
