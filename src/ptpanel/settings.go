package ptpanel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"PortTool/src/ptrate"
	"PortTool/src/ptspec"
)

// The panel's own preferences, beside the executable in porttool_settings.json.
// Kept apart from porttool_ports.json, which says only which COM is which.
// A missing or unreadable file means Chinese.

// SettingsFile overrides where the preferences are kept; tests set it.
var SettingsFile string

var settingsMu sync.Mutex

type panelSettings struct {
	Lang string `json:"lang"`
	// The SWD clock is not kept here: each ST-Link has its own, recorded by
	// its serial number in stlink_swd.json (src/stlink freq.go, user
	// 2026-12-12). An old swd_khz key in this file is ignored.
	// KNXIface is the KNX interface picked last (decision 221): "usb:<path>"
	// or "ip:<ip:port>".
	KNXIface string `json:"knx_iface,omitempty"`
	// KNXKnown are the KNXnet/IP interfaces seen or added before ("ip:port"):
	// each search asks them directly too, since a gateway on another subnet
	// may never hear the multicast search (decision 248).
	KNXKnown []string `json:"knx_known,omitempty"`
}

var langs = map[string]string{"zh": "zh-CN", "en": "en", "de": "de"}

func settingsPath() string {
	if SettingsFile != "" {
		return SettingsFile
	}
	return filepath.Join(dataDir(), "porttool_settings.json")
}

func loadSettings() panelSettings {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	var st panelSettings
	b, err := os.ReadFile(settingsPath())
	if err != nil || json.Unmarshal(b, &st) != nil {
		st = panelSettings{}
	}
	if _, ok := langs[st.Lang]; !ok {
		st.Lang = "zh"
	}
	return st
}

func saveSettings(st panelSettings) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(settingsPath(), append(b, '\n'), 0o644)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body panelSettings
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, 400, m("go.settings.bad_request"))
			return
		}
		// Either field may come alone; the other keeps its stored value.
		cur := loadSettings()
		if body.Lang != "" {
			if _, ok := langs[body.Lang]; !ok {
				writeErr(w, 400, m("go.settings.bad_lang", "lang", body.Lang))
				return
			}
			cur.Lang = body.Lang
		}
		if err := saveSettings(cur); err != nil {
			// 200: the choice still applies to this reload, it just will not
			// be remembered next time; the page says so in words.
			writeJSON(w, 200, map[string]any{"error": m("go.settings.not_saved", "detail", err)})
			return
		}
	}
	writeJSON(w, 200, loadSettings())
}

// handleIndex serves the page with the dictionary and the chosen language
// written into it, so every table on the page is worded before it is read.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	servePage(w, "web/index.html")
}

// servePage is an embedded page with the dictionary and language written in.
func servePage(w http.ResponseWriter, name string) {
	page, err := webFS.ReadFile(name)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	dictionary()
	st := loadSettings()
	words, _ := json.Marshal(dict)
	lang, _ := json.Marshal(st.Lang)
	de, _ := json.Marshal(deOK)
	ti, _ := json.Marshal(isTestInstance)
	addrs, _ := json.Marshal(panelAddrList)
	rates, _ := json.Marshal(ptrate.FieldBytesPerSec)
	// The analog accuracy the page's wording and the calibration table quote,
	// from the port spec table (decision 255): {ana_tol} in the dictionary.
	anaTol := ptspec.AnalogTolPct()
	words = bytes.ReplaceAll(words, []byte("{ana_tol}"), []byte(anaTol))
	page = bytes.Replace(page, []byte(`<html lang="zh-CN">`), []byte(`<html lang="`+langs[st.Lang]+`">`), 1)
	page = bytes.Replace(page, []byte("/*STRINGS*/{}"), words, 1)
	page = bytes.Replace(page, []byte(`/*LANG*/"zh"`), lang, 1)
	page = bytes.Replace(page, []byte("/*DE_REVIEWED*/false"), de, 1)
	// The page marks itself a test instance and shows the panel's addresses
	// (decision 214, the LAN-access decision).
	page = bytes.Replace(page, []byte("/*TESTINSTANCE*/false"), ti, 1)
	page = bytes.Replace(page, []byte("/*ADDRS*/[]"), addrs, 1)
	// What unit each stored rate field holds, for the page's one rate wording (decision 253).
	page = bytes.Replace(page, []byte("/*RATES*/{}"), rates, 1)
	page = bytes.Replace(page, []byte("/*ANATOL*/0"), []byte(anaTol), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(page)
}
