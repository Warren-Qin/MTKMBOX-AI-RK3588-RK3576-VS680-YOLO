#requires -Version 5.1
# SPDX-License-Identifier: CPAL-1.0
# The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
# “License”); you may not use this file except in compliance with the License. You may obtain a copy
# of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
# Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
# computer network and provide for limited attribution for the Original Developer. In addition,
# Exhibit A has been modified to be consistent with Exhibit B.
# Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
# KIND, either express or implied. See the License for the specific language governing rights and
# limitations under the License.
# The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
# The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
# Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

# MTKMBOX · 仅在当前电脑读取 Windows 枚举的显示器 EDID。不会连接盒子、写入注册表或保存原始数据。
[CmdletBinding(DefaultParameterSetName='Local')]
param(
    [Parameter(ParameterSetName='Local')][switch] $Compare,
    [Parameter(ParameterSetName='File',Mandatory=$true)][string] $FileA,
    [Parameter(ParameterSetName='File')][string] $FileB
)
Set-StrictMode -Version 2
$ErrorActionPreference = 'Stop'

function Get-RequiredBlockCount([byte[]] $Data) {
    if ($Data.Length -lt 128 -or [BitConverter]::ToString($Data,0,8) -ne '00-FF-FF-FF-FF-FF-FF-00') {
        throw 'EDID 基础块缺失或头部不正确。'
    }
    $blocks = 1 + [int] $Data[126]
    if ($blocks -eq 2 -and $Data.Length -ge 256 -and $Data[128] -eq 2 -and
        $Data[129] -ge 3 -and $Data[130] -ge 7 -and $Data[130] -le 127 -and
        $Data[132] -eq 0xE2 -and $Data[133] -eq 0x78) {
        $blocks = [Math]::Max([int]$blocks, 1 + [int]$Data[134])
    }
    if ($blocks -gt 4) { throw "原件声明共 $blocks 块，超过测试版的 4 块范围。不会只比较前 4 块。" }
    return $blocks
}

function Test-EdidContent([byte[]] $Data) {
    $count = Get-RequiredBlockCount $Data
    if ($Data.Length -ne 128 * $count) { throw "EDID 应有 $count 块，实际读取长度不符。" }
    for ($block=0; $block -lt $count; ++$block) {
        $sum=0
        for ($i=0; $i -lt 128; ++$i) { $sum += $Data[128*$block+$i] }
        if (($sum % 256) -ne 0) { throw "第 $($block+1) 块校验和不正确。" }
    }
}

function Get-OneEdid($Monitor) {
    [byte[]] $bytes=@()
    $count=1
    for ($i=0; $i -lt $count; ++$i) {
        try {
            $r = Invoke-CimMethod -InputObject $Monitor -MethodName WmiGetMonitorRawEEdidV1Block -Arguments @{ BlockId = [byte]$i } -ErrorAction Stop
            if ($r.ReturnValue -ne 0 -or $r.BlockContent.Count -ne 128) { throw 'invalid block' }
            $bytes += [byte[]] $r.BlockContent
        } catch {
            throw "Windows 没有返回完整的第 $($i+1) 块，无法核实。请检查接线和显卡驱动。"
        }
        $count=Get-RequiredBlockCount $bytes
    }
    Test-EdidContent $bytes
    return ,$bytes
}

function Get-LocalEdid {
    try {
        $monitors=@(Get-CimInstance -Namespace 'root/wmi' -ClassName WmiMonitorDescriptorMethods -ErrorAction Stop | Where-Object { $_.Active })
    } catch {
        throw '无法读取这台电脑的显示器列表。请在 Windows 源电脑上打开 PowerShell。'
    }
    if ($monitors.Count -lt 1) { throw 'Windows 未报告活动显示器。' }
    $ready=@()
    for ($i=0; $i -lt $monitors.Count; ++$i) {
        try {
            [byte[]]$raw=Get-OneEdid $monitors[$i]
            [byte[]]$again=Get-OneEdid $monitors[$i]
            if ([BitConverter]::ToString($raw) -ne [BitConverter]::ToString($again)) { throw '两次读取结果不同，请等显示稳定后重试。' }
            $ready += ,$raw
            $name=''
            foreach ($pos in 54,72,90,108) {
                if ($raw[$pos] -eq 0 -and $raw[$pos+1] -eq 0 -and $raw[$pos+3] -eq 0xFC) {
                    $name=([Text.Encoding]::ASCII.GetString($raw, $pos+5, 13) -replace '[^ -~]', '').Trim()
                }
            }
            Write-Host ("[{0}] {1}  {2} B" -f $ready.Count,$name,$raw.Length)
        } catch {
            Write-Host ("第 {0} 个输出无法核验。{1}" -f ($i+1),$_.Exception.Message)
        }
    }
    if ($ready.Count -eq 0) { throw '没有读到稳定、完整的 EDID。' }
    $index=1
    if ($monitors.Count -gt 1) {
        $choice=Read-Host '请输入需要核对的显示器编号。目标屏读取失败时请直接回车取消'
        if (-not [int]::TryParse($choice,[ref]$index) -or $index -lt 1 -or $index -gt $ready.Count) {
            throw '未选择有效显示器，已停止。'
        }
    }
    return ,$ready[$index-1]
}

function Read-LocalBinary([string]$Name) {
    if ($Name -match '^(\\|//|[a-zA-Z]+://)') { throw '请选择本机的 EDID 二进制文件。' }
    $item=Get-Item -LiteralPath $Name -ErrorAction Stop
    if ($item.PSIsContainer -or $item.Length -gt 512) { throw '请使用不超过 512 B 的 EDID 文件。' }
    [byte[]]$data=[IO.File]::ReadAllBytes($item.FullName)
    Test-EdidContent $data
    return ,$data
}

function Show-EdidDigest([byte[]] $Data) {
    $hasher=[Security.Cryptography.SHA256]::Create()
    try {
        $digest=[BitConverter]::ToString($hasher.ComputeHash($Data)).Replace('-','').ToLowerInvariant()
        Write-Host ("{0} B，共 {1} 块，逐块校验通过" -f $Data.Length,($Data.Length/128))
        Write-Host ("SHA-256  {0}" -f $digest)
    } finally { $hasher.Dispose() }
}

try {
    $offline=($PSCmdlet.ParameterSetName -eq 'File')
    if ($offline) {
        [byte[]]$a=Read-LocalBinary $FileA
    } else {
        if ($Compare) { [void](Read-Host '请让电脑直连原显示器，确认图像稳定后按回车') }
        [byte[]]$a=Get-LocalEdid
    }
    Show-EdidDigest $a
    if ($Compare -or $FileB) {
        if ($offline) {
            [byte[]]$b=Read-LocalBinary $FileB
        } else {
            [void](Read-Host '请将同一个输出口改接盒子 HDMI IN，待 Windows 重新枚举显示器后按回车')
            [byte[]]$b=Get-LocalEdid
        }
        Show-EdidDigest $b
        if ($a.Length -ne $b.Length) { Write-Host '两次长度不同，未通过。'; exit 2 }
        for ($i=0; $i -lt $a.Length; ++$i) {
            if ($a[$i] -ne $b[$i]) {
                Write-Host ("内容不同。首个差异在第 {0} 块，块内偏移 {1}（从 0 开始）。" -f (1+[int][Math]::Floor($i/128)),($i%128))
                exit 2
            }
        }
        Write-Host '两份 EDID 逐字节一致。Windows 可能使用缓存，建议交叉核对盒子回读的长度与摘要。'
    }
} catch {
    Write-Host ("未完成核验。{0}" -f $_.Exception.Message)
    exit 1
}
