package main

var (
	connectingPage     = setupPage{Icon: "wait", Title: "Проверяем подключение к Росли", Busy: true}
	checkingPage       = setupPage{Icon: "wait", Title: "Проверяем драйвер и связь по USB", Busy: true}
	installingPage     = setupPage{Icon: "wait", Title: "Устанавливаем службу", Body: "Ждём подтверждения от Росли.", Busy: true}
	checkingPOSPage    = setupPage{Icon: "wait", Title: "Проверяем кассу и подключение к POS", Busy: true}
	connectedPage      = setupPage{Icon: "ok", Title: "Касса подключена к Росли"}
	posReadyPage       = setupPage{Icon: "ok", Title: "Касса подключена и доступна в POS"}
	waitingForDownload = setupPage{Icon: "wait", Title: "Ждём загрузки драйвера АТОЛ", Body: "Сайт АТОЛ открыт в браузере.", Busy: true}
)

type stageDisplay func(setupPage)

func (display stageDisplay) show(page setupPage) {
	if display != nil {
		display(page)
	}
}

// A modal result may stay open while the user follows its instructions.
// The action must have returned and released its installation lock and
// service handles before we show it. Consent still runs under the lock.
func (display stageDisplay) serviceResult(page setupPage, err error) error {
	if err == cancelled {
		return nil
	}
	if err != nil {
		return err
	}
	display.show(page)
	return nil
}

// The setup flow owns transitions. The dialog owns its controls on one OS thread.
// Never keep the installer waiting for an acknowledgement from a dismissed window.
type progressView struct {
	pages   chan setupPage
	painted chan struct{}
	closed  chan struct{}
}

func (v *progressView) finish() {
	if v.pages != nil {
		close(v.pages)
		<-v.closed
		*v = progressView{}
	}
}

func (v *progressView) start(draw func(<-chan setupPage, chan<- struct{})) bool {
	v.finish()
	// Each successful draw acknowledges exactly one transition before dismissal.
	pages, painted, closed := make(chan setupPage), make(chan struct{}), make(chan struct{})
	v.pages, v.painted, v.closed = pages, painted, closed
	go func() {
		defer close(closed)
		draw(pages, painted)
	}()
	return v.waitForPaint()
}

func (v *progressView) update(page setupPage) bool {
	if v.pages == nil {
		return false
	}
	select {
	case v.pages <- page:
		return v.waitForPaint()
	case <-v.closed:
		return false
	}
}

func (v *progressView) waitForPaint() bool {
	select {
	case <-v.painted:
		return true
	case <-v.closed:
		return false
	}
}
