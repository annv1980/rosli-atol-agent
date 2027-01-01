package main

import (
	"regexp"
	"strings"
)

// Only approved copy and bounded device codes reach the window. Keep
// installer diagnostics and the reason sent to Rosli independent.
type setupFailure struct{ page setupPage }

func (e *setupFailure) Error() string {
	return strings.TrimSpace(e.page.Title + " " + e.page.Body + " " + e.page.Reason)
}

var (
	wrongDevice         = &setupFailure{setupPage{Icon: "error", Title: "Номер кассы не подтверждён", Body: "Проверьте, какая касса подключена по USB."}}
	openReceipt         = &setupFailure{setupPage{Icon: "warn", Title: "АТОЛ не подтвердил закрытие чека", Body: "Проверьте результат последнего задания в Росли. Не пробивайте чек снова."}}
	deviceBusy          = &setupFailure{setupPage{Icon: "error", Title: "Касса занята другой программой", Body: "Проверьте, отключена ли эта касса в WebRequests.", Reason: "Код АТОЛ 3"}}
	unconfirmed         = &setupFailure{setupPage{Icon: "warn", Title: "Подключение пока не подтверждено", Body: "Проверьте результат в «Кассах и терминалах». Не включайте WebRequests и не пробивайте чек снова."}}
	missingSetup        = &setupFailure{setupPage{Icon: "error", Title: "Не удалось найти файл установщика", Body: "Установка не началась. Скачайте установщик заново из Росли."}}
	unreadableSetup     = &setupFailure{setupPage{Icon: "error", Title: "Параметры установки не читаются", Body: "Скачайте установщик заново из Росли."}}
	accessDenied        = &setupFailure{setupPage{Icon: "error", Title: "Windows не разрешила установку", Body: "Запустите файл снова и подтвердите запрос администратора."}}
	invalidPackage      = &setupFailure{setupPage{Icon: "error", Title: "Версия установщика не подтверждена", Body: "Скачайте установщик заново из Росли."}}
	noGrant             = &setupFailure{setupPage{Icon: "warn", Title: "Росли не подтвердила доступ", Body: "Проверьте подключение в Росли и срок действия файла."}}
	conflict            = &setupFailure{setupPage{Icon: "error", Title: "Установщик не может изменить службу", Body: "Проверьте подключение в Росли. Служба и журнал сохранены."}}
	driverRoot          = &setupFailure{setupPage{Icon: "error", Title: "Папка для установки драйвера не найдена", Body: "Проверьте права администратора Windows."}}
	driverFolder        = &setupFailure{setupPage{Icon: "error", Title: "Не удалось подготовить папку для драйвера", Body: "Проверьте права администратора Windows."}}
	differentDriver     = &setupFailure{setupPage{Icon: "error", Title: "Драйвер АТОЛ не прошёл проверку", Body: "Нужна версия 10.10.9.0. Драйвер не заменён. Обратитесь в поддержку."}}
	downloadFailed      = &setupFailure{setupPage{Icon: "error", Title: "Не удалось получить драйвер АТОЛ 10.10.9.0", Body: "Установка остановлена."}}
	installUncertain    = &setupFailure{setupPage{Icon: "warn", Title: "Установка драйвера не подтверждена", Body: "Проверьте в Windows, установлен ли драйвер АТОЛ 10.10.9.0."}}
	startUnknown        = &setupFailure{setupPage{Icon: "warn", Title: "Запуск службы не подтверждён", Body: "В Росли нажмите «Проверить связь». Не пробивайте чек снова."}}
	queryUnknown        = &setupFailure{setupPage{Icon: "warn", Title: "Состояние службы неизвестно", Body: "Проверьте связь с кассой в Росли."}}
	unverifiedUSB       = &setupFailure{setupPage{Icon: "warn", Title: "Номер кассы не подтверждён", Body: "Проверьте, к той ли кассе подключён USB-кабель и включено ли питание."}}
	stoppedOnly         = &setupFailure{setupPage{Icon: "warn", Title: "Остановка службы не подтверждена", Body: "Проверьте интернет на кассовом компьютере. В Росли нажмите «Проверить связь»."}}
	reconnectUnknown    = &setupFailure{setupPage{Icon: "warn", Title: "Служба не подтвердила запрос", Body: "В Росли нажмите «Проверить связь». Если касса не ответит, обратитесь в поддержку."}}
	notIdle             = &setupFailure{setupPage{Icon: "warn", Title: "Служба не подтвердила, что свободна", Body: "Проверьте последний чек в Росли. Если связь не восстановится, обратитесь в поддержку."}}
	foreignService      = &setupFailure{setupPage{Icon: "warn", Title: "Не удалось проверить службу этой кассы", Body: "Проверьте компьютер и версию службы. Привязка сохранена."}}
	incompatibleVersion = &setupFailure{setupPage{Icon: "error", Title: "Нет совместимой версии для замены", Body: "Служба и журнал сохранены."}}
	changeBusy          = &setupFailure{setupPage{Icon: "warn", Title: "Версия службы не изменена", Body: "Проверьте результат последней операции в Росли."}}
	changeUnknown       = &setupFailure{setupPage{Icon: "warn", Title: "Версия службы не подтверждена", Body: "Обратитесь в поддержку. Не повторяйте оплату и не пробивайте чек снова."}}
)

var usbReason = regexp.MustCompile(`^usb_(open|settings)_-?[0-9]{1,10}$`)

func identificationError(reason string) (string, error) {
	const code = "device_unavailable"
	const usb = "Проверьте питание кассы и USB-кабель."
	p := setupPage{Icon: "error", Title: "Касса не ответила", Body: usb}
	switch reason {
	case "wrong_device":
		return "wrong_device", wrongDevice
	case "device_busy":
		return "device_busy", notIdle
	case "receipt_state":
		return code, openReceipt
	case "usb_open_3", "usb_settings_3":
		return "device_busy", deviceBusy
	case "usb_ambiguous":
		p.Title = "Не удалось определить одну кассу АТОЛ"
		p.Body = "Проверьте, что к компьютеру подключена одна касса АТОЛ. Привязка не изменена."
	case "program_files":
		p.Title = "Папка с драйвером недоступна"
		p.Body = "Проверьте права администратора Windows."
	case "driver_hash":
		p.Title = "Драйвер АТОЛ не прошёл проверку"
		p.Body = "Проверьте установку драйвера 10.10.9.0 в Windows."
	case "driver_load":
		p.Title = "Драйвер АТОЛ не запустился"
		p.Body = "Проверьте установку драйвера 10.10.9.0 в Windows."
	case "driver_version":
		p.Title = "Версии драйвера и библиотеки не совпали"
		p.Body = "Проверьте установку драйвера АТОЛ 10.10.9.0 в Windows."
	case "unavailable":
	default:
		if !usbReason.MatchString(reason) {
			return code, &setupFailure{p}
		}
		if strings.HasPrefix(reason, "usb_settings_") {
			p.Title = "Не удалось настроить связь по USB"
		} else {
			p.Title = "Не удалось открыть USB-порт"
		}
	}
	p.Reason = "Код проверки " + reason
	return code, &setupFailure{p}
}
