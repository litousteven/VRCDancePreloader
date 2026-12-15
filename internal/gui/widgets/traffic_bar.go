package widgets

import (
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/eduardolat/goeasyi18n"
	"github.com/wzhqwq/VRCDancePreloader/internal/hijack"
	"github.com/wzhqwq/VRCDancePreloader/internal/i18n"
	"github.com/wzhqwq/VRCDancePreloader/internal/utils"
)

// NewTrafficBar creates a status bar showing the speed and hit count of
// traffic that actually reached VRCDancePreloader.
func NewTrafficBar() fyne.CanvasObject {
	dot := canvas.NewCircle(theme.Color(theme.ColorNameDisabled))
	label := widget.NewLabel("")

	row := container.NewHBox(
		container.NewGridWrap(fyne.NewSize(10, 10), dot),
		label,
	)
	bar := container.NewVBox(widget.NewSeparator(), container.NewPadded(row))

	go func() {
		var last hijack.TrafficSnapshot
		lastTime := time.Now()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()

		for range ticker.C {
			snapshot := hijack.GetTrafficSnapshot()
			now := time.Now()
			elapsed := now.Sub(lastTime).Seconds()
			if elapsed <= 0 {
				elapsed = 0.5
			}
			speed := float64(snapshot.Bytes-last.Bytes) / elapsed
			if speed < 0 {
				speed = 0
			}
			speedText := strings.TrimSpace(utils.PrettyByteSize(int64(speed))) + "/s"
			text := i18n.T("traffic_status", goeasyi18n.Options{
				Data: map[string]interface{}{
					"Speed":    speedText,
					"Hits":     snapshot.Hits,
					"Requests": snapshot.Requests,
					"Total":    strings.TrimSpace(utils.PrettyByteSize(snapshot.Bytes)),
				},
			})
			active := !snapshot.LastActivity.IsZero() && now.Sub(snapshot.LastActivity) < 3*time.Second
			dotColor := theme.Color(theme.ColorNameDisabled)
			if active {
				dotColor = theme.Color(theme.ColorNameSuccess)
			}

			fyne.Do(func() {
				label.SetText(text)
				dot.FillColor = dotColor
				dot.Refresh()
			})

			last = snapshot
			lastTime = now
		}
	}()

	return bar
}
