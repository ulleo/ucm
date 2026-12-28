window.bindPageGestures = function (stage, art, options) {
  const listeners = new AbortController()
  const fingers = new Map()
  const leaves = new Map([...stage.querySelectorAll('.leaf')].map(el => [Number(el.dataset.d), el]))
  let scale = 1, x = 0, y = 0
  let offset = 0, frame = null
  let start, dragged, pinched, doubleTap, pending

  // 图片和手指都以阅读区中心为原点。短边居中，长边不能拖出空白。
  function point(event) {
    const rect = stage.getBoundingClientRect()
    return {
      x: (event.clientX - rect.left - rect.width / 2) * stage.clientWidth / rect.width,
      y: (event.clientY - rect.top - rect.height / 2) * stage.clientHeight / rect.height,
    }
  }

  function paint() {
    const maxX = Math.max(0, (art.offsetWidth * scale - stage.clientWidth) / 2)
    const maxY = Math.max(0, (art.offsetHeight * scale - stage.clientHeight) / 2)
    x = Math.min(maxX, Math.max(-maxX, x))
    y = Math.min(maxY, Math.max(-maxY, y))
    art.style.transform = `translate(${x}px, ${y}px) scale(${scale})`
  }

  // 每一页都移动相同距离，前后页始终紧贴当前页。
  function slide(dx) {
    offset = dx
    for (const [d, leaf] of leaves) {
      leaf.style.transform = `translateX(${d * 100}%) translateX(${dx}px)`
    }
  }

  // 松手后补完剩余距离才换页。划动不足、取消或没有相邻页时回弹。
  function settle(direction) {
    if (!leaves.has(direction)) direction = 0
    const from = offset, to = -direction * stage.clientWidth
    const began = performance.now()
    function tick(now) {
      const t = Math.max(0, Math.min(1, (now - began) / 180))
      slide(to + (from - to) * (1 - t) ** 3)
      if (t < 1) frame = requestAnimationFrame(tick)
      else {
        frame = null
        if (direction) options.step(direction)
      }
    }
    if (from !== to) frame = requestAnimationFrame(tick)
    else if (direction) options.step(direction)
  }

  // 缩放时让两指中点下的内容跟随手指。
  function zoomAt(target, from, to = from) {
    const next = Math.min(4, Math.max(1, target))
    x = to.x + (x - from.x) * next / scale
    y = to.y + (y - from.y) * next / scale
    scale = next
    paint()
    options.onZoom(scale)
  }

  function cancelTap() {
    clearTimeout(pending?.timer)
    pending = null
  }

  function down(event) {
    if (event.button !== 0 || frame !== null) return
    event.preventDefault()
    stage.setPointerCapture(event.pointerId)
    const p = point(event)
    fingers.set(event.pointerId, p)
    if (fingers.size === 1) {
      start = p
      dragged = pinched = false
      doubleTap = pending && distance(pending, p) < 36
    } else {
      pinched = true
      if (offset) slide(0)
    }
    cancelTap()
  }

  const distance = (a, b) => Math.hypot(a.x - b.x, a.y - b.y)
  const middle = (a, b) => ({ x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 })

  function move(event) {
    const prev = fingers.get(event.pointerId)
    if (!prev) return
    const p = point(event)
    fingers.set(event.pointerId, p)
    if (fingers.size === 2) {
      const [a, b] = fingers.values()
      const other = a === p ? b : a
      const ratio = distance(p, other) / Math.max(1, distance(prev, other))
      zoomAt(scale * ratio, middle(prev, other), middle(p, other))
    } else if (fingers.size === 1) {
      if (distance(p, start) >= 8) dragged = true
      if (!dragged && !pinched) return
      if (scale > 1) {
        x += p.x - prev.x
        y += p.y - prev.y
        paint()
      } else if (!pinched) {
        const dx = Math.max(-stage.clientWidth, Math.min(stage.clientWidth, p.x - start.x))
        if (offset || Math.abs(dx) > Math.abs(p.y - start.y)) {
          slide(leaves.has(-Math.sign(dx)) ? dx : dx * 0.15)
        }
      }
    }
  }

  // 只在最后一指正常松开时判定一次。捏合和取消都不能触发翻页。
  function end(event) {
    if (!fingers.has(event.pointerId)) return
    if (event.type === 'pointerup') move(event)
    else pinched = true
    const p = fingers.get(event.pointerId)
    fingers.delete(event.pointerId)
    if (fingers.size) return
    if (pinched) return settle(0)
    if (dragged) {
      const dx = p.x - start.x, dy = p.y - start.y
      const turn = scale === 1 && Math.abs(dx) >= 48 && Math.abs(dx) > 1.4 * Math.abs(dy)
      settle(turn ? -Math.sign(dx) : 0)
    } else if (scale === 1 && Math.abs(p.x) > stage.clientWidth * 0.22) {
      options.step(Math.sign(p.x))
    } else if (doubleTap) {
      zoomAt(scale === 1 ? 2.5 : 1, p)
    } else {
      // 原始大小时，只有中间区域需要区分单击和双击。
      const timer = setTimeout(() => {
        pending = null
        if (Math.abs(p.x) > stage.clientWidth * 0.22) options.step(Math.sign(p.x))
        else options.toggle()
      }, 290)
      pending = { ...p, timer }
    }
  }

  function wheel(event) {
    if (scale === 1 || event.ctrlKey || event.metaKey || event.altKey) return
    event.preventDefault()
    cancelTap()
    const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? stage.clientHeight : 1
    x -= event.deltaX * unit
    y -= event.deltaY * unit
    paint()
  }

  function stop() {
    cancelTap()
    if (frame !== null) cancelAnimationFrame(frame)
    frame = null
    if (offset) slide(0)
    const ids = [...fingers.keys()]
    fingers.clear()
    for (const id of ids) {
      if (stage.hasPointerCapture(id)) stage.releasePointerCapture(id)
    }
  }

  function reset() {
    stop()
    scale = 1
    x = y = 0
    paint()
    options.onZoom(scale)
  }

  const handlers = {
    pointerdown: down, pointermove: move, pointerup: end,
    pointercancel: end, lostpointercapture: end, wheel,
  }
  for (const [type, handler] of Object.entries(handlers)) {
    stage.addEventListener(type, handler, { signal: listeners.signal, passive: false })
  }
  reset()
  return {
    zoom() { stop(); zoomAt(scale === 1 ? 2.5 : 1, { x: 0, y: 0 }) },
    reset,
    destroy() { listeners.abort(); stop() },
  }
}
