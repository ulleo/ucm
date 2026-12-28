// 一次性原型：普通盒子误进手机界面后，能否只用遥控器切到电视并在重启后保留选择？
window.interfaceDemo = function (root, done) {
  const labels = { auto: "自动", phone: "手机", tv: "电视" }
  let device = { box: false, choice: "auto", connected: true }
  let current, focus, restarted

  function effectiveMode() {
    return current.choice === "auto" ? (current.box ? "phone" : "tv") : current.choice
  }

  function open(box) {
    // 只有显式重演首次连接才创建一台新盒子。取消演示不影响已连接设备。
    current = box ? { box: true, choice: "auto", connected: false } : { ...device }
    focus = box ? "switch" : current.choice
    restarted = false
    render()
  }

  function select(action) {
    restarted = false
    if (action === "back") return done()
    if (action === "connect") {
      device = { ...current, connected: true }
      return done()
    }
    if (action === "switch") {
      current.choice = effectiveMode() === "phone" ? "tv" : "phone"
      focus = current.choice === "tv" ? "connect" : "switch"
    } else if (action === "restart") {
      current = { ...device }
      focus = current.choice
      restarted = true
    } else {
      current.choice = action
      device = { ...current }
      focus = action
    }
    render()
  }

  function move(action) {
    focus = action
    const target = root.querySelector(`[data-mode="${focus}"]`)
    root.querySelector(".mode-focus")?.classList.remove("mode-focus")
    target.classList.add("mode-focus")
    target.focus({ preventScroll: true })
  }

  function key(k) {
    if (k === "Escape") return done()
    if (k === "Enter") return select(focus)
    // 电视设置页的两个底部按钮并排，按上都应回到同一行。
    if (current.connected && effectiveMode() === "tv" && (focus === "restart" || focus === "back")) {
      if (k === "ArrowUp") move("tv")
      if (k === "ArrowLeft") move("restart")
      if (k === "ArrowRight") move("back")
      return
    }
    const step = { ArrowUp: -1, ArrowDown: 1, ArrowLeft: -1, ArrowRight: 1 }[k]
    if (!step) return
    const order = Array.from(root.querySelectorAll("[data-mode]"), b => b.dataset.mode)
    const next = order[order.indexOf(focus) + step]
    if (next) move(next)
  }

  function button(id, text, detail = "") {
    const checked = id in labels ? `aria-pressed="${id === current.choice}"` : ""
    return `<button type="button" data-mode="${id}" ${checked}>
      <span>${text}</span>${detail ? `<small>${detail}</small>` : ""}
    </button>`
  }

  function render() {
    const { box, connected, choice } = current
    const phone = effectiveMode() === "phone"
    const mode = phone ? "手机界面" : "电视界面"
    const controls = connected
      ? `${button("auto", "自动", box ? "本机识别为手机" : "本机识别为电视")}
         ${button("phone", "手机", "触控操作")}
         ${button("tv", "电视", "遥控器操作")}
         <div class="mode-actions">
           ${button("restart", "模拟重启")}${button("back", "返回演示书架")}
         </div>`
      : `${phone ? "" : button("connect", "连接样例书库")}
         ${button("switch", phone ? "切换到电视界面" : "切换到手机界面")}
         ${button("back", "退出演示")}`
    const hint = connected
      ? (restarted ? `模拟重启完成，已恢复「${labels[choice]}」。` : "选择立即生效，仅在本次演示中保留。")
      : (phone ? "登录前就能用遥控器切换到电视界面。" : "连接样例书库即可试读，无需输入密码。")

    root.innerHTML = `
      <div class="mode-demo ${phone ? "mode-phone" : ""}">
        <div class="mode-summary">
          <div class="mode-device">${box ? "普通安卓盒子" : "标准电视设备"} · ${connected ? "样例书库已登录" : "未登录"}</div>
          <h2>${mode}</h2>
          <p>${choice === "auto" ? "自动识别" : "本机选择"} · ${labels[effectiveMode()]}</p>
          <p role="status">${hint}</p>
        </div>
        <div class="mode-panel">
          <h3>${connected ? "界面模式" : "连接书库"}</h3>
          ${controls}
        </div>
        <div class="mode-guide">方向键移动　 确认键选择　 返回键退出演示</div>
      </div>`
    move(focus)
  }

  root.addEventListener("click", e => {
    const button = e.target.closest("[data-mode]")
    if (button) select(button.dataset.mode)
  })
  root.addEventListener("focusin", e => {
    const id = e.target.dataset.mode
    if (id && id !== focus) move(id)
  })
  return { key, open }
}
