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

import {build} from 'esbuild'
import {readFileSync,writeFileSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {resolve} from 'node:path'
const dir=fileURLToPath(new URL('../',import.meta.url))
const out=process.argv[2]
if(!out)throw Error('请指定要生成的 HTML 路径')
const image='data:image/png;base64,'+readFileSync(resolve(dir,'public/mt-logo.png')).toString('base64')
const license=readFileSync(resolve(dir,'public/three-license.txt'),'utf8')
const {outputFiles}=await build({stdin:{
 contents:"import {openPlaza} from './track/plaza/index.js';openPlaza(document.querySelector('link').href,false)",
 resolveDir:dir},format:'iife',bundle:true,minify:true,legalComments:'inline',write:false,outfile:'plaza.js'})
const css=outputFiles.find(f=>f.path.endsWith('.css')).text
const js=outputFiles.find(f=>f.path.endsWith('.js')).text.replace(/<\/script/gi,'<\\/script')
writeFileSync(out,`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>MTKMBOX 人物跟拍训练场</title><link rel="icon" href="${image}"><style>${css}</style></head><body><!--${license}--><script>${js}</script></body></html>`)
