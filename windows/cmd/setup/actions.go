package main

func transitionPage(serial string) setupPage {
	return setupPage{Icon: "link", Title: "Перейти с WebRequests на службу Росли?", Body: "Касса АТОЛ № " + serial + " ответила по USB. После перехода вкладку Росли можно закрыть.", Action: "Подтвердить переход"}
}
func startPage(serial string) setupPage {
	return setupPage{Icon: "start", Title: "Запустить службу?", Body: "Касса № " + serial + ". Служба остановлена. Перед запуском проверим номер кассы по USB.", Action: "Запустить службу"}
}
func reconnectPage(serial string) setupPage {
	return setupPage{Icon: "refresh", Title: "Возобновить обмен с Росли?", Body: "Касса № " + serial + ". Служба работает. Перезапуск не нужен.", Action: "Возобновить обмен"}
}

var (
	requestSent       = setupPage{Icon: "info", Title: "Запрос на запуск передан Windows", Body: "В Росли нажмите «Проверить связь» у этой кассы и дождитесь ответа."}
	reconnectAccepted = setupPage{Icon: "info", Title: "Служба приняла запрос", Body: "В Росли нажмите «Проверить связь» у этой кассы и дождитесь ответа."}
)

func versionPrompt(serial string, p versionPlan) setupPage {
	current := "Касса № " + serial + ". Текущая версия " + p.before.Active.Version + "."
	page := setupPage{Icon: "up", Title: "Обновить службу до версии " + p.next.Version + "?", Body: current,
		Action: "Обновить службу", Detail: "Касса временно станет недоступна. Привязка и журнал сохранятся."}
	if p.rollback {
		page.Icon = "back"
		page.Title = "Вернуть версию " + p.next.Version + "?"
		page.Action = "Вернуть версию " + p.next.Version
	}
	return page
}

func installedVersion(version string) setupPage {
	return setupPage{Icon: "info", Title: "Установлена версия " + version, Body: "В Росли нажмите «Проверить связь». Если служба была остановлена, выберите «Восстановить связь»."}
}
