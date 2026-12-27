package relay

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestTrialWatchdogOnlyForUnansweredSale(t *testing.T) {
	for _, mode := range []string{"usb", "power", "smooth", "during", "early"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := trialCommand(1)
				exits := make(chan int, 2)
				expire := func(n int) { exits <- n }
				for _, j := range []nativeJob{{Action: "recover", Index: 1}, {Action: "inspect", Index: 1}, {Action: "submit", Index: 2, Task: &c}, {Action: "submit", Index: 3, Task: &c}, {Action: "submit", Index: 0, Task: &c}} {
					if j.saleTimer(mode, expire) != nil {
						t.Fatal("not a sale")
					}
				}
				j := nativeJob{Action: "submit", Index: 1, Task: &c}
				wait := map[string]time.Duration{"usb": 90 * time.Second, "power": 90 * time.Second, "early": 250 * time.Millisecond, "during": 2200 * time.Millisecond}[mode]
				timer := j.saleTimer(mode, expire)
				if wait == 0 {
					if timer != nil {
						t.Fatal("unexpected timer")
					}
					return
				}
				time.Sleep(wait - time.Millisecond)
				synctest.Wait()
				if len(exits) != 0 || !timer.Stop() {
					t.Fatal("early exit")
				}
				time.Sleep(2 * wait)
				synctest.Wait()
				if len(exits) != 0 {
					t.Fatal("canceled timer")
				}
				j.saleTimer(mode, expire)
				time.Sleep(wait)
				synctest.Wait()
				want := 89
				if mode == "usb" || mode == "power" {
					want = 92
				}
				if len(exits) != 1 || <-exits != want {
					t.Fatal("lost timeout")
				}
			})
		})
	}
}
