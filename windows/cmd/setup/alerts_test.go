package main

import (
	"strings"
	"testing"
)

func TestIdentificationAlertAndReport(t *testing.T) {
	for _, test := range []struct{ reason, report, title, shown string }{
		{"wrong_device", "wrong_device", "Номер кассы не подтверждён", ""},
		{"receipt_state", "device_unavailable", "АТОЛ не подтвердил закрытие чека", ""},
		{"usb_settings_3", "device_busy", "Касса занята другой программой", "Код АТОЛ 3"},
		{"usb_open_3", "device_busy", "Касса занята другой программой", "Код АТОЛ 3"},
		{"usb_open_241", "device_unavailable", "Не удалось открыть USB-порт", "Код проверки usb_open_241"},
		{"usb_settings_-1", "device_unavailable", "Не удалось настроить связь по USB", "Код проверки usb_settings_-1"},
		{"unavailable", "device_unavailable", "Касса не ответила", "Код проверки unavailable"},
		{"program_files", "device_unavailable", "Папка с драйвером недоступна", "Код проверки program_files"},
		{"driver_hash", "device_unavailable", "Драйвер АТОЛ не прошёл проверку", "Код проверки driver_hash"},
		{"driver_load", "device_unavailable", "Драйвер АТОЛ не запустился", "Код проверки driver_load"},
		{"driver_version", "device_unavailable", "Версии драйвера и библиотеки не совпали", "Код проверки driver_version"},
		{"usb_open_3\nprivate", "device_unavailable", "Касса не ответила", ""},
		{grantSecret, "device_unavailable", "Касса не ответила", ""},
	} {
		report, err := identificationError(test.reason)
		p := err.(*setupFailure).page
		if report != test.report || p.Title != test.title || p.Reason != test.shown || p.Action != "" || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), grantSecret) {
			t.Fatal("wrong message for device failure", test.title)
		}
	}
}

func TestDialogsUseActualRegisterAndVersion(t *testing.T) {
	const number = "000123456789012345678901234567"
	for _, page := range []setupPage{transitionPage(number), startPage(number), reconnectPage(number)} {
		if !strings.Contains(page.Body, number) || page.Action == "" || page.License || page.Prototype {
			t.Fatal("wrong consent", page.Title)
		}
	}
	for _, rollback := range []bool{false, true} {
		from, to := "1.23.456", "2.44.12"
		if rollback {
			from, to = to, from
		}
		plan := versionPlan{before: installationVersions{Active: buildIdentity{Version: from}}, next: buildIdentity{Version: to}, rollback: rollback}
		p := versionPrompt(number, plan)
		if !strings.Contains(p.Body, number) || !strings.Contains(p.Body, from) || !strings.Contains(p.Title, to) || !strings.Contains(p.Detail, "недоступна") || rollback != strings.Contains(p.Action, to) {
			t.Fatal(p)
		}
		result := installedVersion(to)
		if !strings.Contains(result.Title, to) || result.Action != "" || !strings.Contains(result.Body, "Проверить связь") {
			t.Fatal("unconfirmed register claimed")
		}
	}
	for _, p := range []setupPage{requestSent, reconnectAccepted} {
		if p.Icon != "info" || !strings.Contains(p.Body, "дождитесь ответа") || strings.Contains(p.Body, "подключена") {
			t.Fatal("premature success")
		}
	}
}
