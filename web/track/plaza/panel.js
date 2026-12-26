// SPDX-License-Identifier: CPAL-1.0
// The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
// “License”); you may not use this file except in compliance with the License. You may obtain a copy
// of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
// Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
// computer network and provide for limited attribution for the Original Developer. In addition,
// Exhibit A has been modified to be consistent with Exhibit B.
// Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
// KIND, either express or implied. See the License for the specific language governing rights and
// limitations under the License.
// The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
// The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
// Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

export function panel(logo, integrated){
 return `<canvas id="court" aria-label="第一人称人物移动训练场" tabindex="0"></canvas>
 <div class="vignette"></div>
 <div class="topline">
  <div class="mark"><img src="${logo}" alt=""><span>MTKMBOX<span style="display:block;font:12px/1.5 system-ui;letter-spacing:normal">© MT血手哥<br>www.mtkmbox.com</span></span></div>
  <span class="section-title">人物跟拍训练场</span>
  <div class="indicator"><i></i><span id="state">场景预览</span><em></em><b id="rate">—</b> FPS</div>
 </div>
 <div class="frame-corners" aria-hidden="true"><i></i><i></i><i></i><i></i></div>
 <div class="focus" aria-hidden="true"><b></b></div>
 <div class="crop" hidden></div>
 <div class="metrics" hidden><span>计时 <b id="time">0.0</b> s</span><span>最近人物 <b id="drift">—</b> px</span><span>跟准占比 <b id="lock">—</b></span></div>
 <div class="keys" hidden><span><kbd>W A S D</kbd> 移动　<kbd>Shift</kbd> 加速</span><span><kbd>空格</kbd> 暂停人物</span><span><kbd>↑ ↓</kbd> 调速</span><span><kbd>C</kbd> 相机</span><span><kbd>H</kbd> 中心点　<kbd>V</kbd> 范围框</span><span><kbd>R</kbd> 复位</span><span><kbd>Esc</kbd> 退出</span></div>
 <button class="grab" hidden>点击锁定鼠标 · 也可拖动</button>
 <button class="leave" hidden>结束测试</button>
 <section class="console">
  <div class="console-head"><div><div class="index"><i></i> 02　/　MOTION LAB</div><h1>人物跟拍</h1></div>
  <div class="actions">${integrated?'<a href="./track.html">小车场地 ↗</a>':''}<button id="help" aria-label="操作指南" title="操作指南">?</button></div></div>
  <div class="inputs">
   <label>人数<select id="amount"><option value="1">单人</option><option value="3">3 人</option><option value="5" selected>5 人</option></select></label>
   <label>移动范围<select id="range"><option value="short">短距折返</option><option value="normal" selected>中距折返</option><option value="wide">长距折返</option></select></label>
   <label>起始距离<select id="depth"><option value="-1" selected>远景 · 同小车</option><option value="0">适配 320</option><option value="6">近 · 6 m</option><option value="9">中 · 9 m</option><option value="13">远 · 13 m</option></select></label>
   <label>人物速度<output id="velocity"></output><input aria-label="人物速度" id="pace" type="range" min=".5" max="6" step=".25" value="2"></label>
  </div>
  <div class="bar"><button class="start"><i></i>开始跟拍</button><button id="extra" aria-expanded="false">相机设置 <span>⌄</span></button><span id="hint">鼠标转动视角 · 空格暂停</span></div>
  <div class="additional" hidden>
   <label>灵敏度<output id="gain"></output><input id="sens" type="range" min=".1" max="3" step=".05" value="1"></label>
   <label>中心点不透明度<output id="dotValue"></output><input id="dot" type="range" min="0" max="100" step="5" value="60"></label>
   <label><input id="hideDot" type="checkbox"> 隐藏中心点</label>
   <label><input type="checkbox" id="prop" checked> 手持相机</label>
   <label><input type="checkbox" id="crop"> 320 × 320 范围框</label>
  </div>
  <p id="result" role="status" hidden></p>
 </section>
 <dialog><h2>跟拍指南</h2>
 <p>点击开始后，使用鼠标转动镜头，W、A、S、D 自由移动机位，按住 Shift 加速，可走到人物跟前。按 R 返回起点。无法锁定鼠标时，按住画面拖动转向。手机可直接拖动。</p>
 <p>按空格暂停或继续人物移动，↑ ↓ 调整速度，R 重新开始，C 显隐相机，H 显隐中心点，V 显隐范围框，Esc 结束。多人交叉时，统计会取最靠近中心的人物。</p>
 <p>跟准占比按画面中心距最近可见人物的躯干参考点不超过 12 个渲染像素的时间统计，暂停期间不计。FPS 是网页渲染帧率。范围框按浏览器报告的像素比显示。「远景 · 同小车」按小车场地的画面比例自动拉远，人物高度约 64 像素。需要更大的人物时可选「适配 320」。该模式按渲染分辨率设置初始机位，搭配单人短距折返使用。</p>
 <p>速度为橙衣人物的直线速度，其他人物以不同速度折返。配合盒子时，请在 HDMI 源电脑全屏打开，并在检测页选择人物类别。官方 COCO 模型中为 person（0）。本页不改变设备设置，不使用真实摄像头。</p>
 <form method="dialog"><button>知道了</button></form></dialog>`
}
