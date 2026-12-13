package stlinkusb

// Our own STM32H743 option-byte write, for the brownout-reset level (BOR_LEV)
// ONLY. The board needs BOR_LEV = 3 (2.7 V); ST ships it at 0 (~1.6 V, effectively
// off), which lets the chip start from a half-risen 3.3 V and fault (TODO-fixture
// 124, BOOT-SEQUENCE.md). PortTool sets it automatically over the ST-Link when a
// powered board appears (decision 218, user 2026-12-07: 「BOR 根据芯片自动设置，不用
// 提醒」).
//
// The register facts are from RM0433 and verified against OpenPLC_BootLoader's
// Drivers/CMSIS stm32h743xx.h (FLASH_TypeDef at FLASH_R_BASE = 0x52002000, the
// OPTSR/OPTCR/OPTKEYR bit definitions) and the HAL (stm32h7xx_hal_flash.h option
// keys, stm32h7xx_hal_flash.c HAL_FLASH_OB_Unlock / _Launch / _Lock and
// FLASH_OB_WaitForLastOperation). It is written from those facts, not copied.
//
// This is the ONLY code in this package that writes flash option bytes. It
// changes nothing but BOR_LEV: it copies OPTSR_CUR into OPTSR_PRG verbatim and
// sets only bits 3:2 to 0b11, refuses if RDP is not 0xAA or the chip looks
// secured or a prior change errored, and after programming reads OPTSR_CUR back
// and checks BOR_LEV == 3 with every other bit unchanged. It never erases flash,
// never resets and never halts the core: the HAL performs the identical sequence
// from running code (no core halt needed for option programming).
//
// On OPTSTART and reset: on the STM32H7 the option-byte change is applied by
// setting OPTSTART and waiting for OPT_BUSY to clear; the new values load into
// OPTSR_CUR automatically WITHOUT a CPU reset (HAL_FLASH_OB_Launch issues no
// reset, unlike the F4/F7 OB_Launch). So this code does not reset the board and
// none is required; the new BOR level is in effect once OPT_BUSY clears, which
// is why we verify by reading OPTSR_CUR back. The brownout detector uses the new
// level from then on. The user accepts one restart if a board happens to be
// power-cycled afterwards.

import (
	"fmt"
	"time"
)

// STM32H743 FLASH option-byte registers (FLASH_R_BASE = 0x52002000; offsets from
// the FLASH_TypeDef in stm32h743xx.h).
const (
	flashOPTKEYR   = 0x52002008 // Flash option key register (offset 0x08)
	flashOPTCR     = 0x52002018 // Flash option control register (offset 0x18)
	flashOPTSR_CUR = 0x5200201C // Flash option status current register (offset 0x1C)
	flashOPTSR_PRG = 0x52002020 // Flash option status to program (offset 0x20)
	flashOPTCCR    = 0x52002024 // Flash option clear control register (offset 0x24)
)

// Option-byte unlock keys (stm32h7xx_hal_flash.h FLASH_OPT_KEY1/KEY2).
const (
	optKey1 = 0x08192A3B
	optKey2 = 0x4C5D6E7F
)

// Bit fields we read or write (stm32h743xx.h FLASH_OPTSR / FLASH_OPTCR).
const (
	optBusyBit     = 1 << 0        // OPTSR OPT_BUSY: option change ongoing
	borLevMask     = 0x3 << 2      // OPTSR BOR_LEV, bits 3:2
	borLevWant     = 0x3 << 2      // BOR_LEV = 3 (2.7 V), the value the board needs
	rdpMask        = 0xFF << 8     // OPTSR RDP, bits 15:8
	rdpLevel0      = 0xAA << 8     // RDP = 0xAA: readout protection level 0 (none)
	securityBit    = 1 << 21       // OPTSR SECURITY: security enable
	optChangeErrB  = 1 << 30       // OPTSR OPTCHANGEERR: option change error flag
	optLockBit     = 1 << 0        // OPTCR OPTLOCK
	optStartBit    = 1 << 1        // OPTCR OPTSTART
	optClrChangeEr = 1 << 30       // OPTCCR CLR_OPTCHANGEERR
)

// borWaitTimeout bounds the OPT_BUSY poll after OPTSTART. The actual change is
// milliseconds; this is a generous ceiling so a stuck probe/chip gives up.
const borWaitTimeout = 3 * time.Second

// BORLevel returns the BOR_LEV field (0..3) of an OPTSR value.
func BORLevel(optsr uint32) int { return int((optsr & borLevMask) >> 2) }

// computeBORPrg returns the OPTSR_PRG word to write so BOR_LEV becomes 3 and
// every other bit keeps its value from OPTSR_CUR (cur). It refuses (error, and a
// zero word) when the chip must not be touched: RDP is not 0xAA (not level 0, so
// writing options is unsafe / could lock the chip), the security bit is set, or a
// previous option change left OPTCHANGEERR set. It is pure so it is unit-tested
// on a fake register file, including every refusal case.
func computeBORPrg(cur uint32) (uint32, error) {
	if cur&rdpMask != rdpLevel0 {
		return 0, fmt.Errorf("RDP 不是 0xAA（读出保护不是 0 级，OPTSR_CUR=0x%08X），拒绝写选项字节", cur)
	}
	if cur&securityBit != 0 {
		return 0, fmt.Errorf("芯片开了安全特性（OPTSR_CUR=0x%08X），拒绝写选项字节", cur)
	}
	if cur&optChangeErrB != 0 {
		return 0, fmt.Errorf("上一次选项字节修改报了错（OPTCHANGEERR，OPTSR_CUR=0x%08X），先查清再说", cur)
	}
	prg := (cur &^ borLevMask) | borLevWant
	if err := checkOnlyBOR(cur, prg); err != nil {
		return 0, err
	}
	return prg, nil
}

// checkOnlyBOR confirms a and b differ in nothing but the BOR_LEV field. It is
// the invariant used both before writing (cur vs prg) and after (cur vs the value
// read back): every other option bit must be untouched.
func checkOnlyBOR(a, b uint32) error {
	if (a &^ borLevMask) != (b &^ borLevMask) {
		return fmt.Errorf("选项字节里 BOR_LEV 以外的位变了（0x%08X -> 0x%08X）", a, b)
	}
	return nil
}

// BORResult is what the BOR ensure read, decided and verified on one board, so a
// bench run and the panel log can be checked word by word (decision 218).
type BORResult struct {
	SN       string `json:"sn"`
	UID      string `json:"uid,omitempty"`
	Before   uint32 `json:"before"`    // OPTSR_CUR before
	After    uint32 `json:"after"`     // OPTSR_CUR after (== before when nothing changed)
	LevBefore int   `json:"lev_before"`
	LevAfter  int   `json:"lev_after"`
	Changed  bool   `json:"changed"` // true only when a write happened
	OK       bool   `json:"ok"`      // BOR_LEV == 3 and nothing else moved
}

// ensureBOR reads OPTSR_CUR and, when BOR_LEV is not 3, programs it to 3 and
// verifies. It runs over an already-open SWD session (enterSWD done by the
// caller) and writes nothing but the option bytes. It never resets or halts.
func (s *session) ensureBOR() (BORResult, error) {
	var r BORResult
	cur, err := s.read32(flashOPTSR_CUR)
	if err != nil {
		return r, fmt.Errorf("读 OPTSR_CUR 失败：%w", err)
	}
	r.Before, r.After = cur, cur
	r.LevBefore, r.LevAfter = BORLevel(cur), BORLevel(cur)
	if BORLevel(cur) == 3 {
		r.OK = true
		return r, nil
	}
	prg, err := computeBORPrg(cur)
	if err != nil {
		return r, err
	}

	// Unlock the option bytes if locked (OPTKEYR key1 then key2), confirm unlocked.
	oc, err := s.read32(flashOPTCR)
	if err != nil {
		return r, fmt.Errorf("读 OPTCR 失败：%w", err)
	}
	if oc&optLockBit != 0 {
		if err := s.write32(flashOPTKEYR, optKey1); err != nil {
			return r, fmt.Errorf("写 OPTKEYR key1 失败：%w", err)
		}
		if err := s.write32(flashOPTKEYR, optKey2); err != nil {
			return r, fmt.Errorf("写 OPTKEYR key2 失败：%w", err)
		}
		if oc, err = s.read32(flashOPTCR); err != nil {
			return r, fmt.Errorf("解锁后读 OPTCR 失败：%w", err)
		}
		if oc&optLockBit != 0 {
			return r, fmt.Errorf("解锁选项字节失败（OPTCR 还锁着，0x%08X）", oc)
		}
	}

	// Write OPTSR_PRG, then start the change (OPTSTART), poll OPT_BUSY.
	if err := s.write32(flashOPTSR_PRG, prg); err != nil {
		return r, fmt.Errorf("写 OPTSR_PRG 失败：%w", err)
	}
	if err := s.write32(flashOPTCR, oc|optStartBit); err != nil {
		return r, fmt.Errorf("写 OPTSTART 失败：%w", err)
	}
	if err := s.waitOptBusy(); err != nil {
		_ = s.relockOptions()
		return r, err
	}

	// Check the change error flag, then relock.
	after, err := s.read32(flashOPTSR_CUR)
	if err != nil {
		_ = s.relockOptions()
		return r, fmt.Errorf("改完读 OPTSR_CUR 失败：%w", err)
	}
	if after&optChangeErrB != 0 {
		_ = s.write32(flashOPTCCR, optClrChangeEr) // clear the error flag
		_ = s.relockOptions()
		return r, fmt.Errorf("选项字节修改出错（OPTCHANGEERR，OPTSR_CUR=0x%08X）", after)
	}
	if err := s.relockOptions(); err != nil {
		return r, err
	}

	// Verify: BOR_LEV == 3 and every other bit unchanged from before.
	r.After = after
	r.LevAfter = BORLevel(after)
	r.Changed = true
	if BORLevel(after) != 3 {
		return r, fmt.Errorf("改完 BOR_LEV 还是 %d，不是 3（OPTSR_CUR=0x%08X）", BORLevel(after), after)
	}
	if err := checkOnlyBOR(cur, after); err != nil {
		return r, err
	}
	r.OK = true
	return r, nil
}

// waitOptBusy polls OPTSR_CUR's OPT_BUSY until it clears or the timeout passes.
func (s *session) waitOptBusy() error {
	deadline := time.Now().Add(borWaitTimeout)
	for {
		v, err := s.read32(flashOPTSR_CUR)
		if err != nil {
			return fmt.Errorf("等 OPT_BUSY 时读 OPTSR_CUR 失败：%w", err)
		}
		if v&optBusyBit == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("选项字节修改超时（OPT_BUSY 一直是 1，OPTSR_CUR=0x%08X）", v)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// relockOptions sets OPTLOCK again (best-effort read-modify-write).
func (s *session) relockOptions() error {
	oc, err := s.read32(flashOPTCR)
	if err != nil {
		return fmt.Errorf("重新上锁前读 OPTCR 失败：%w", err)
	}
	if err := s.write32(flashOPTCR, oc|optLockBit); err != nil {
		return fmt.Errorf("重新上锁选项字节失败：%w", err)
	}
	return nil
}

// ReadBOR opens the ST-Link with serial sn, enters SWD without reset/halt, reads
// the chip UID and OPTSR_CUR, and reports the brownout level - strictly read-only,
// it writes nothing. The test instance refuses it (RefuseReal). Before/After hold
// the same OPTSR_CUR value (nothing changed); OK is true when BOR_LEV is already 3.
func ReadBOR(sn string) (BORResult, error) {
	busMu.Lock()
	defer busMu.Unlock()
	if RefuseReal {
		return BORResult{}, errRefused
	}
	ops, err := openers()
	if err != nil {
		return BORResult{}, err
	}
	for _, open := range ops {
		t, err := open()
		if err != nil {
			continue
		}
		got, serr := t.Serial()
		if serr != nil || got != sn {
			_ = t.Close()
			continue
		}
		s := &session{t: t}
		if eerr := s.enterSWD(); eerr != nil {
			_ = t.Close()
			return BORResult{SN: sn}, eerr
		}
		r := BORResult{SN: sn}
		if uid, uerr := s.readMem32(UIDBase, 12); uerr == nil {
			r.UID = formatUID(uid)
		}
		cur, rerr := s.read32(flashOPTSR_CUR)
		s.exitDebug()
		_ = t.Close()
		if rerr != nil {
			return r, fmt.Errorf("读 OPTSR_CUR 失败：%w", rerr)
		}
		r.Before, r.After = cur, cur
		r.LevBefore, r.LevAfter = BORLevel(cur), BORLevel(cur)
		r.OK = BORLevel(cur) == 3
		return r, nil
	}
	return BORResult{}, fmt.Errorf("没找到序列号 %s 的 ST-Link", sn)
}

// EnsureBOR opens the ST-Link with serial sn, enters SWD without reset/halt,
// reads the chip UID, ensures BOR_LEV == 3 (programming the option bytes only
// when needed) and leaves a running board running. The test instance refuses it
// (RefuseReal), like every other real-probe write. It returns what it read,
// changed and verified; on any mismatch it returns an error and stops - it never
// retries blindly.
func EnsureBOR(sn string) (BORResult, error) {
	busMu.Lock()
	defer busMu.Unlock()
	if RefuseReal {
		return BORResult{}, errRefused
	}
	ops, err := openers()
	if err != nil {
		return BORResult{}, err
	}
	for _, open := range ops {
		t, err := open()
		if err != nil {
			continue
		}
		got, serr := t.Serial()
		if serr != nil || got != sn {
			_ = t.Close()
			continue
		}
		s := &session{t: t}
		if err := s.enterSWD(); err != nil {
			_ = t.Close()
			return BORResult{SN: sn}, err
		}
		res, berr := s.ensureBOR()
		res.SN = sn
		if uid, uerr := s.readMem32(UIDBase, 12); uerr == nil {
			res.UID = formatUID(uid) // for the log line only
		}
		s.exitDebug()
		_ = t.Close()
		return res, berr
	}
	return BORResult{}, fmt.Errorf("没找到序列号 %s 的 ST-Link", sn)
}
