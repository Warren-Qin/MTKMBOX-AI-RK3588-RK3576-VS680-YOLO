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

#include <assert.h>
#include <errno.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include "constants.h"

typedef uint8_t u8;
typedef uint32_t u32;
typedef uint64_t u64;
#define NSEC_PER_SEC 1000000000ULL
#define system_wq 1
static u64 sim_ns;
static u64 ktime_get_boottime_ns(void) { return sim_ns; }
struct device { int unused; };
struct v4l2_device { int unused; };
struct v4l2_edid { u32 pad, start_block, blocks, reserved[5]; u8 *edid; };
struct mutex { bool held; unsigned acquisitions; };
struct hdcp_stub { void (*hdcp2_connect_ctrl)(struct hdcp_stub *, bool); };
#define regmap_write(...) ((void)0)
struct rk_hdmirx_dev {
    bool hpd_on, force_off;
    struct hdcp_stub *hdcp;
#include "cache.h"
    struct device *dev;
    struct v4l2_device v4l2_dev;
    struct mutex work_lock;
    int hdmi_irq, dma_irq, bound_cpu, delayed_work_hotplug, edid_version;
};
struct hdmirx_stream { struct rk_hdmirx_dev *hdmirx_dev; };
struct file { struct hdmirx_stream *stream; };
#define video_drvdata(f) ((f)->stream)
#define dev_info(dev, ...) ((void)(dev))
#define dev_err(dev, ...) ((void)(dev))
#define print_hex_dump(...) ((void)0)
#define v4l2_dbg(level, dbg, dev, ...) ((void)(dev))
#define msecs_to_jiffies(t) (t)
#define EDID_READ_EN(v) ((v) << 0)
#define EDID_WRITE_EN(v) ((v) << 1)
#define EDID_SLAVE_ADDR(v) ((v) << 8)
#define EDID_READ_EN_MASK EDID_READ_EN(1)
#define EDID_WRITE_EN_MASK EDID_WRITE_EN(1)
#define EDID_SLAVE_ADDR_MASK EDID_SLAVE_ADDR(0x7f)
enum { DMA_CONFIG10, DMA_CONFIG11, DMA_STATUS14, RK_IRQ_HDMIRX_HDMI,
       RK_SIP_FIQ_CTRL_FIQ_DIS, RK_SIP_FIQ_CTRL_FIQ_EN };
static int debug;
static struct {
    u8 ram[512];
    unsigned mode, wpos, rpos, writes, reads, hpd, plugout, irq, fiq, scheduled, updates;
    bool masked[2], fiq_off;
    int corrupt_at;
    bool wrap_256;
} hw = {.corrupt_at = -1};
static void mutex_lock(struct mutex *m) {
    assert(!m->held); m->held = true; ++m->acquisitions;
}
static void mutex_unlock(struct mutex *m) { assert(m->held); m->held = false; }
static bool tx_5v_power_present(struct rk_hdmirx_dev *d) { return true; }
static void hdmirx_plugout(struct rk_hdmirx_dev *d) { ++hw.plugout; }
static void hdmirx_hpd_config(struct rk_hdmirx_dev *d, bool high) {
    assert(d->work_lock.held && (!high || d->edid_ram_valid)); ++hw.hpd;
}
static void disable_irq(int n) {
    assert((unsigned)n < 2 && !hw.masked[n]); hw.masked[n] = true; ++hw.irq;
}
static void enable_irq(int n) {
    assert((unsigned)n < 2 && hw.masked[n]); hw.masked[n] = false; ++hw.irq;
}
static void sip_fiq_control(int cmd, int irq, int arg) {
    assert(irq == RK_IRQ_HDMIRX_HDMI && arg == 0);
    assert(cmd == (hw.fiq_off ? RK_SIP_FIQ_CTRL_FIQ_EN : RK_SIP_FIQ_CTRL_FIQ_DIS));
    hw.fiq_off = !hw.fiq_off; ++hw.fiq;
}
static void mod_delayed_work_on(int cpu, int wq, int *work, int delay) {
    assert(wq == system_wq && delay == 1000); ++hw.scheduled;
}
static void hdmirx_update_bits(struct rk_hdmirx_dev *d, int reg, unsigned mask, unsigned val) {
    assert(reg == DMA_CONFIG11 && !(val & ~mask));
    hw.mode = (hw.mode & ~mask) | val;
    assert((hw.mode & 3) != 3);
    if (hw.mode & EDID_WRITE_EN_MASK) {
        assert((hw.mode & EDID_SLAVE_ADDR_MASK) == EDID_SLAVE_ADDR(0x50));
        hw.wpos = 0;
    }
    if (hw.mode & EDID_READ_EN_MASK) hw.rpos = 0;
    ++hw.updates;
}
static void hdmirx_writel(struct rk_hdmirx_dev *d, int reg, u32 v) {
    assert(reg == DMA_CONFIG10 && (hw.mode & EDID_WRITE_EN_MASK) && hw.wpos < sizeof hw.ram);
    hw.ram[hw.wrap_256 ? hw.wpos % 256 : hw.wpos] = (u8)v ^ (hw.wpos == (unsigned)hw.corrupt_at);
    ++hw.wpos; ++hw.writes;
}
static u32 hdmirx_readl(struct rk_hdmirx_dev *d, int reg) {
    assert(reg == DMA_STATUS14 && (hw.mode & EDID_READ_EN_MASK) && hw.rpos < sizeof hw.ram);
    unsigned offset = hw.rpos++;
    ++hw.reads; return hw.ram[hw.wrap_256 ? offset % 256 : offset];
}

#include "extracted.h"
_Static_assert(EDID_NUM_BLOCKS_MAX == 4 && EDID_BLOCK_SIZE == 128, "unexpected driver capacity");
_Static_assert(sizeof edid_init_data_340M == 256 && sizeof edid_init_data_600M == 256, "factory size");
_Static_assert(sizeof(((struct rk_hdmirx_dev *)0)->edid) == 512, "driver cache size");
static struct rk_hdmirx_dev dev = {.hdmi_irq = 0, .dma_irq = 1};
static struct hdmirx_stream stream = {&dev};
static struct file file = {&stream};
static void idle(void) {
    assert(!(hw.mode & 3) && !hw.masked[0] && !hw.masked[1] && !hw.fiq_off && !dev.work_lock.held);
}
static int get(struct v4l2_edid *q) {
    unsigned before = dev.work_lock.acquisitions;
    int ret = hdmirx_get_edid(&file, NULL, q);
    assert(dev.work_lock.acquisitions == before + 1);
    idle(); return ret;
}
static void verify(unsigned n, const u8 *bytes) {
    struct v4l2_edid q = {0};
    assert(!get(&q) && q.blocks == n);
    u8 out[513];
    q = (struct v4l2_edid){.blocks = 1, .edid = out};
    mutex_lock(&dev.work_lock);
    hdmirx_hpd_ctrl(&dev, true);
    assert(dev.hpd_on == (n != 0));
    mutex_unlock(&dev.work_lock);
    if (!n) { assert(get(&q) == -ENODATA); return; }
    assert(!memcmp(hw.ram, bytes, n * 128) && !memcmp(dev.edid, bytes, n * 128));
    for (unsigned i = 0; i < n; ++i) {
        memset(out, 0xa5, sizeof out);
        q = (struct v4l2_edid){.start_block = i, .blocks = UINT32_MAX, .edid = out};
        assert(!get(&q) && q.blocks == n - i);
        assert(!memcmp(out, bytes + i * 128, q.blocks * 128) && out[q.blocks * 128] == 0xa5);
        q.blocks = 1;
        assert(!get(&q) && q.blocks == 1 && !memcmp(out, bytes + i * 128, 128));
    }
    q.start_block = n; assert(get(&q) == -EINVAL);
    q.start_block = 1; q.blocks = 0; assert(get(&q) == -EINVAL);
    q.start_block = 0; q.pad = 1; assert(get(&q) == -EINVAL);
}
static void set(unsigned n, u8 *bytes, int expected) {
    struct v4l2_edid q = {.blocks = n, .edid = bytes};
    unsigned w = hw.writes, r = hw.reads, s = hw.scheduled;
    assert(hdmirx_set_edid(&file, NULL, &q) == expected);
    idle();
    assert(hw.writes - w == n * 128 && hw.reads - r == (n > 2 ? n * 128 : 0));
    assert(hw.scheduled - s == (unsigned)(!expected && n));
    assert(dev.edid_ram_valid == (!expected && n));
    assert(!dev.hpd_on);
    if (!expected && n) {
        mutex_lock(&dev.work_lock);
        const unsigned transitions = hw.hpd;
        sim_ns += NSEC_PER_SEC - 1;
        hdmirx_hpd_ctrl(&dev, true);
        assert(!dev.hpd_on && hw.hpd == transitions);
        ++sim_ns;
        mutex_unlock(&dev.work_lock);
    }
    if (!expected) verify(n, bytes);
}
static void replay(unsigned n, const u8 *bytes) {
    unsigned w = hw.writes;
    memset(hw.ram, 0, sizeof hw.ram);
    mutex_lock(&dev.work_lock);
    assert(!hdmirx_edid_init_config(&dev));
    mutex_unlock(&dev.work_lock);
    idle(); assert(hw.writes - w == n * 128);
    verify(n, bytes);
}
int main(void) {
    u8 a[512], b[512];
    for (unsigned i = 0; i < 512; ++i) {
        a[i] = (u8)(i * 13 + (i / 128) * 43 + 1); b[i] = a[i] ^ 0x5a;
    }
    dev.edid_version = HDMIRX_EDID_340M; replay(2, edid_init_data_340M);
    dev.edid_version = HDMIRX_EDID_600M; replay(2, edid_init_data_600M);
    puts("PASS 340M and 600M factory arrays and initialization (2 blocks each)");
    for (unsigned n = 0; n <= 4; ++n) {
        set(n, a, 0); replay(n, a);
    }
    puts("PASS S/G_EDID 0-4, user replay, offset reads, clipping and invalid ranges");
    puts("PASS HPD remains low until the vendor reconnect interval has elapsed");
    __typeof__(hw) before; memcpy(&before, &hw, sizeof hw);
    struct v4l2_edid q = {.blocks = 5, .edid = NULL};
    assert(hdmirx_set_edid(&file, NULL, &q) == -E2BIG && q.blocks == 4);
    q.blocks = 1; q.start_block = 1;
    assert(hdmirx_set_edid(&file, NULL, &q) == -EINVAL);
    q.start_block = 0; q.pad = 1;
    assert(hdmirx_set_edid(&file, NULL, &q) == -EINVAL);
    assert(!memcmp(&before, &hw, sizeof hw)); verify(4, a);
    puts("PASS 5 blocks, bad start and bad pad rejected before HPD, IRQ, FIQ or RAM access");
    for (unsigned n = 3; n <= 4; ++n) {
        set(4, a, 0);
        hw.corrupt_at = (int)n * 128 - 1;
        set(n, b, -EIO);
        assert(hw.ram[hw.corrupt_at] != b[hw.corrupt_at]);
        verify(0, NULL);
        assert(!memcmp(dev.edid, a, sizeof a));
        assert(!dev.edid_ram_valid && dev.edid_blocks_written == 4);
        hw.corrupt_at = -1; replay(4, a);
        assert(dev.edid_ram_valid);
        hw.corrupt_at = 128 * (int)(n - 1);
        mutex_lock(&dev.work_lock);
        assert(hdmirx_edid_init_config(&dev) == -EIO);
        mutex_unlock(&dev.work_lock); idle();
        verify(0, NULL); assert(!dev.edid_ram_valid && dev.edid_blocks_written == 4);
        assert(!memcmp(dev.edid, a, sizeof a));
        hw.corrupt_at = -1; replay(4, a);
        set(n, b, 0); replay(n, b);
        printf("PASS block %u corruption -> -EIO, invisible cache, clean recovery\n", n);
    }
    set(2, a, 0);
    hw.corrupt_at = 256; set(4, b, -EIO);
    verify(0, NULL);
    assert(dev.edid_blocks_written == 2 && !memcmp(dev.edid, a, 256));
    hw.corrupt_at = -1; replay(2, a);
    for (unsigned n = 3; n <= 4; ++n) {
        hw.wrap_256 = true;
        set(n, b, -EIO); verify(0, NULL);
        assert(dev.edid_blocks_written == 2);
        replay(2, a);
        hw.wrap_256 = false;
    }
    puts("PASS simulated 256-byte address wrap on distinct extended blocks detected and recovered");
    set(0, NULL, 0); replay(0, NULL);
    dev.edid_version = HDMIRX_EDID_340M; replay(2, edid_init_data_340M);
    puts("PASS valid flag, locked GET, failure preserving last good length/data and resume retry");
    return 0;
}
