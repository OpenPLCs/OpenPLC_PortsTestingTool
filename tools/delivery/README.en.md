# OpenPLC fixture - how to use it

中文：`README.zh-CN.html`

This folder is everything. No development tools are needed.

## 1. Install one program

**STM32CubeProgrammer** - a free download from ST.

<https://www.st.com/en/development-tools/stm32cubeprog.html>

⚠️ **Not** STM32CubeIDE. What is needed is the small programmer, not the whole development environment. The ST-Link driver is installed with it.

## 2. Double-click `start.cmd`

It is the only entry point. It shows a menu:

```
    1) Flash the firmware  (ST-Link connected, board powered)
    2) Open the test panel (RS232 control port connected)
    3) Both                (flash, then open the panel)
    4) 看使用说明（中文）
    5) Read the guide (English)
    0) Quit
```

Type a number and press Enter. After each job it returns to the menu.

**Only one panel runs on a machine at a time.** Start a second one while a panel
is already open and it will not serve a second panel: it prints "PortTool is
already running", names the address of the one already running, opens it in the
browser, and exits. To change a board or the wiring, just use the panel already
open.

**Other computers on the same LAN can open the panel too.** The panel is not only
on this machine: the console (and the footer of the panel's R&D page) lists
several addresses: this computer's `http://127.0.0.1:<port>/` and this computer's
addresses on the local network, such as `http://10.32.2.178:65432/`. Type that LAN
address into the browser on another computer or a phone on the same network and
it opens the panel and operates the board (outputs, relays, flashing) just like
here. **There is no login; anyone on the same network can operate the board**, so
use it only on a network you trust. On first start Windows Firewall asks once;
allow it on **private networks** (no administrator, no rule to add yourself).

## 3. Test the ports

Choose 2 (or 3) and the browser opens the **fixture test big screen**: one tile per station. "Wiring (by station)" on the left lists each station's cables; click a station to open its wiring, where "Change" picks the RS232 control port, the RS485 / CAN adapters, the reference board and the ST-Link. "+ Add station" below the tiles adds one. Once a board is plugged in the tile moves on by itself: click "Flash" when the board has no fixture firmware or an old one; when the wiring is recognised the tile stops at "Wired": ① function test starts when you click "Start", the later steps go on by themselves, and the tile shows which item it is on. On a failure LED3 on the board lights; click "Continue" to redo that step. "Start over" in the tile's "⋯" menu works at any time: it stops the running step, clears the aging task on the board and this board's progress, and goes back to "Wired". Click a tile for that board's page: one tab per step listing each item's settings, criterion, reading and result, and the shipping sheet at the end. After ①, PortTool writes the aging task into the board and the tile says to unplug it for the oven; powered in the oven the board runs and times it by itself (LED3 blinks slowly), and once it is plugged back and the wiring is recognised, "Start" reads the result for ③. What each step tests, which aging items run for how long (type a number, pick minutes or hours), the board temperature limit during aging (°C, default 60; aging only), how many seconds before DO / relay → DI moves to the next relay (default 10) and whether USB is "Not connected" or "USB run-along" are set under "Template" at the top left (the ticked aging items run at once; RS485, CAN and KNX only send during aging and are judged in ⑤): there can be several templates, each save raises its version, and boards plugged in after "Use this template" are tested with it; "Export" saves the selected template together with the criteria plan in use and the AI / AO ranges as one file, and "Import" on another PC loads it to run the same tests there (it replaces that PC's ranges and criteria plan; the template is saved as a copy and nothing existing is overwritten). The right side lists boards in the oven and the latest results from every station.

Choose "R&D test" under "Test type" at the top left to open the test panel described below, and "Fixture test" in the same place to go back to the big screen. Whichever you chose opens next time. On the PC outside the aging room choose "USB run-along" and click "Start run-along": the aging boards reach this PC through USB hubs and PortTool keeps reading each board's USB (aging with USB set to "USB run-along" in the template needs it); the table has a row per board, red after 10 s without data; closing the browser does not stop it, closing PortTool does, and it resumes when PortTool opens again. Click "User guide" at the top of the panel for a detailed guide with screenshots marking where to click at each step.

The "Wiring" column on the left: R&D testing is station 1, and which port each cable is on follows station 1's wiring registration; click the column to open the registration and change a port. At the bottom, "Boards connected to this PC" has one line per real board: its UID and where it is seen (control port, ST-Link, the board's USB); the control port row itself shows no ID. For a board seen only on USB the panel compares its USB serial with the UIDs it remembers (the serial is computed from the UID and cannot be worked back): a match shows that UID, otherwise "UID unknown (seen on USB only)" - connect that board once on RS232 or through an ST-Link and it is remembered. The remembered UIDs are in `porttool_boards.json` beside the exe. When the board runs the test build of the fixture firmware for the modified KNX transmit circuit, the board version in the top bar is followed by "TX inverted test build" (same version number as the normal build, explained in its "?"); that build is only for boards with the modified circuit.

1. **Step 1: connect the control port**: in the wiring registration, pick the board's **RS232 control port** for "Control port RS232" (usually the USB-serial adapter plugged into this PC, terminals C05/C06); click "Find it" if you do not know which (it works while connected too: the panel drops its own connection and asks every serial port again; only a port another program holds is reported as in use). When the control port stops answering, its row says "Not answering", or "Busy, ignores commands" while the board still sends data (usually a running test filling the line; stop it). With an ST-Link registered the panel also looks at the chip through it, read only, without resetting or stopping the board, and adds "Board is running (RS232 not getting through)", "Board crashed (…)" or "ST-Link cannot read the board". From then on the panel connects by itself whenever the board is plugged in with the fixture firmware running; there is no Connect button. Without a board, pick "Simulated board" on the "ST-Link" line of the wiring registration (not among the control ports): the whole panel then runs on the simulated board. Bluetooth serial ports are not listed
2. **Step 2: connect the other ports**: connect only what the ports you test need. A green dot on a row means it is connected, a gray one means it is not; hover over a gray row to see why, and click Retry next to it to try again. Retry on RS485 and CAN, and "Find it" in the wiring registration, search from scratch: the panel lets go of the adapters it holds, and an old choice this search does not recognise is dropped. Each row shows only a short value (port name, IP, "Plugged in"); hover over it for the full text. Drag the edge of this left column, or of the log column on the far right of R&D testing, to change its width; the width is kept for next time. This part is grouped by machine: the board under test, the reference board and this PC's own devices, each headed by its name. The rows only show the port the wiring registration chose; there is no dropdown and no Connect button: a test opens the port when it starts and closes it when it ends. RS485 and CAN are recognised and chosen by themselves after connecting; pick them in the wiring registration only if that fails
   - If a test reports "Serial port busy", click "**Force release ports**" on the right: it stops the running tests and closes the ports the panel has open; a port that still will not close is named, held by another program
3. **R&D test** runs items one by one, once or for a set time; on the DI, DO, AI, AO and relay pages pick the **wiring** in the page header: loop-back (the loop-back harness, the board judges itself), reference board, other instrument (for a temperature chamber or EMC lab: DI and AI are judged against the values you set, DO, AO and relays only output the values you set for outside instruments to watch) or by hand, one choice shared by DI, DO and relays and one by AI and AO; with loop-back wiring, make sure DI and DO are good before testing the relays (they are judged through the board's own DO and DI). The fixture test runs on the big screen ("Test type" at the top left): in the functional test the DI, AI, DO, AO and relay port cards each have a "Test method" drop-down, loop-back harness, reference board or outside instrument (AO has no outside instrument), and list only that method's items; putting one of DI, DO and relays on the loop-back harness puts the other two on it too, and the same for AI and AO; with the relays on the harness, make sure DI and DO are good first, otherwise every relay counts as faulty; with the reference board set to "Not used" in the wiring registration, the DI, AI, DO and relay test method defaults to outside instrument, AO items start unticked, and the test still starts. The ⑤ user-level test redoes the ① functional test on the board package: the same items, the same wiring, and it runs once too. Both run RS232, RS485 and CAN once on every baud rate (against the reference board, the reference board follows on CAN), and the network test once by DHCP and once with the address the board got set as a fixed one; a failure says which rate or address. RS232 at 230400 needs an adapter that supports it. KNX is tested by the exchange with the PC: plug a KNX interface into the PC. DO drop under load and DO PWM need a person with a multimeter and an oscilloscope and start unticked; ticked, the card says in red that a person is needed, and the question is answered on the station's tile on the big screen. A step passes when every ticked item ran and passed; a ticked item that is not wired (no KNX interface, say) fails the step, and a red note says to untick it in the configuration and start again. In the log, each line of data from the board has a line under it saying what every number is, with its unit
4. In the R&D test, pick a port in the middle; its item cards appear on the right, each showing its peer and adjustable parameters (one per line); the goal, how to test (steps to follow), what to connect and what counts as a pass sit behind the "Details" button at the right of the card header. Each port page tests on its own and they run side by side (once or for a set time), going on when you switch to another port; a test that needs a port another test is using does not start. A port that fails stops on its own and lights the fault lamp; the other ports go on. The port list shows "Output on", "Reading" or "Testing" (a timed test with the time left) on the right, and "Stop all" above the list stops them all and records the results; switching the test type or closing the page stops them all
5. Tick the cards to run and click Start. Anything a person has to measure or look at comes up as a question marked 🍍; fill it in

**No commands to remember.**

⚠️ On the R&D test's "Clock (crystal)" page, "Crystal drive level and start-up margin" changes the crystal's drive level. With "All" it switches back to medium-low by itself when it ends or is stopped; **a single level you set stays on the board, even after a reset**: click "Restore factory level" (or run "All" once) to go back.

Every pass limit (the Ethernet, USB and SD card rate floors, the analog tolerances, the crystal's drift limit and so on) is in **`port-specs.json` (the port spec table)** beside PortTool; a test plan only names which entry it uses and writes no number. Edit the file and it takes effect, no rebuild; once edited, the report's "limit version" says `edited` with the file's fingerprint. A broken file stops PortTool with the entry at fault; to get the initial values back, delete the file (it is written again at the next start) or run `PortTool specs --reset`. All of them are engineering starting points today, waiting for your sign-off.

⚠️ Some pass limits (for example the crystal's deviation, drift and start-up time limits) are not verified yet: the panel gives a default and the card says where it comes from. **Change them on the card; leave one empty to record without judging.**

⚠️ Opening the panel also opens a black window. **Do not close it** while testing: closing it stops the panel.

⚠️ Do not delete the `plans` folder next to it - **what counts as a pass for every test is written there**. Without it the panel shows readings but cannot give a verdict.

⚠️ Do not delete the `stage6` folder either - step 6 (the user-level test) uses the bootloader, IAPTool and demo in it.

## 4. Where a multimeter is needed

Values the board cannot read back itself, such as analog output current or a loaded digital output, make the panel stop and ask what the multimeter reads; it judges what you type. For a loaded digital output, type supply voltage minus DO terminal voltage (supply 20 V, terminal 19.9 V: type 0.1); it is judged against "Drop limit" on its card (the default comes from the port spec table; you can change it, or leave it empty to only record). Only in the R&D test; the full fixture test reads them on the reference board and asks nobody.

Analog calibration is in the **R&D test** only: type the multimeter reading at each point, the panel fits each channel's k and b, keeps them on this PC, and "Burn into board" writes them over the control port (no ST-Link needed).

## 5. On Linux

The Linux files are in this same folder. Everything above applies, except for the points below.

1. **Entry point**: in a terminal, go to this folder and run `bash start.sh`. It shows the same menu as `start.cmd`. Do not double-click it: that usually just opens it as text.
2. **Install the Linux STM32CubeProgrammer**: same download page. Install it in the default place (`~/STMicroelectronics/STM32Cube/STM32CubeProgrammer` or `/usr/local/STMicroelectronics/STM32Cube/STM32CubeProgrammer`), or put its `bin` on PATH, and the menu and the panel find it.
3. **Serial port access**: your user must be in the `dialout` group, or the serial ports will not open. Run `sudo usermod -aG dialout $USER`, then log out and back in.
4. **KNX USB interface**: on Linux it goes through `/dev/hidraw*`, which only root can open by default. Add a udev rule to open it up, for example `SUBSYSTEM=="hidraw", ATTRS{idVendor}=="<vendor id>", MODE="0666"` in `/etc/udev/rules.d/99-knx-usb.rules` (find the vendor id with `lsusb`), then unplug and replug the interface.
5. **The panel runs in the terminal**: after choosing 2 (or 3), the panel runs in the terminal `start.sh` is in. Ctrl+C stops it and returns to the menu. Only press it when testing is done.
