# fyne.io/systray, as Smolcorp builds it

This folder is the tray library the Windows and Linux app uses, kept here so every build reads these files and fetches no fork.

- **From:** the Go module `fyne.io/systray`, version `v1.12.2`, whose go.sum hash is `h1:Y8DZxgLHsVQt6rY9Zrkkg+j67S7vv/1F2viOWKPpVeA=`. Every file of that module is here as it was published, LICENSE included (Apache 2.0, unchanged), except its `example/` folder, which is left out: nothing of Smolcorp's builds it. The one layout difference: Git keeps `systray_test.go` with Unix line ends, as it keeps every text file in this repo.
- **How it's used:** the repo's go.mod has `replace fyne.io/systray => ./third_party/systray`, so `go build` reads this folder, not the module from the network. desktop's `TestTheTrayIsOurVendoredSystray` checks that this line is there.
- **What's added:** two files; no other file's code changed:
  - `systray_balloon_windows.go`: `ShowBalloon(title, text string) error`, a balloon on the tray's own icon (`Shell_NotifyIcon(NIM_MODIFY)` with `NIF_INFO`). It sends its own copy of the icon's window and ID, so the tray's icon, tooltip and menu stay as they were.
  - `systray_balloon_other.go`: on Mac and Linux, `ShowBalloon` shows nothing and returns an error.
- **Why:** Smolcorp tells the person at the computer when it lets their General Manager back in without a click. On Windows that notice is a balloon on Smolcorp's own tray icon. systray v1.12.2 has no balloon call, and keeps the icon's window and ID private.

To check this copy against the published module, compare the two folders: they differ only by this file, the two added above, the `example/` folder left out, and `systray_test.go`'s line ends. desktop's `TestTheTrayIsOurVendoredSystray` also pins one SHA-256 over every file here, so changing any of them, the two added ones and this file included, turns that row red until a new review.
