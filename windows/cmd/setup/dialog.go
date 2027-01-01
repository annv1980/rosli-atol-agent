package main

const (
	panelWidth   = 636
	panelHeight  = 308
	caption      = "Служба Росли для АТОЛ"
	termsURL     = "https://integration.atol.ru/eula/"
	prototypeURL = "https://github.com/annv1980/rosli-atol-agent"
)

type setupPage struct {
	Icon, Title, Body, Action string
	Detail, Reason            string
	License, Prototype        bool
	Busy                      bool
}

var connectPage = setupPage{
	Icon: "install", Title: "Подключить кассу к Росли?",
	Body:   "Установим службу и, если нужно, официальный драйвер АТОЛ.",
	Action: "Установить", License: true, Prototype: true,
}

var driverPage = setupPage{
	Icon: "install", Title: "Установить драйвер АТОЛ?",
	Body:   "Для подключения нужен официальный драйвер 10.10.9.0.",
	Action: "Установить", License: true,
}

type control int

const (
	label control = iota
	accept
	dismiss
	terms
	prototype
	cross
	divider
	busyBar
)

func (role control) button() bool {
	switch role {
	case accept, dismiss, terms, prototype, cross:
		return true
	}
	return false
}

const firstControl = 100

func selected(items []component, command, focus uintptr) control {
	if command == 2 { // Escape
		return dismiss
	}
	if command == 1 { // Enter
		command = focus
	}
	index := int(command) - firstControl
	if index < 0 || index >= len(items) || !items[index].Role.button() {
		return label
	}
	return items[index].Role
}

func (p setupPage) link(c control) string {
	switch {
	case c == terms && p.License:
		return termsURL
	case c == prototype && p.Prototype:
		return prototypeURL
	}
	return ""
}
