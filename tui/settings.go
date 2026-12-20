package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gdamore/tcell/v2"
	"io"
	"libreshelf/config"
	"reflect"
	"strconv"
	"strings"
)

func (m *model) settingsKey(event *tcell.EventKey) {
	groups := m.settingsSchema()
	if len(groups) == 0 {
		return
	}
	if m.group >= len(groups) {
		m.group = len(groups) - 1
	}
	fields := groups[m.group].Fields
	switch event.Key() {
	case tcell.KeyUp:
		if m.settingsFocus {
			if m.setting > 0 {
				m.setting--
			}
		} else if m.group > 0 {
			m.group--
			m.setting = 0
		}
	case tcell.KeyDown:
		if m.settingsFocus {
			if m.setting+1 < len(fields) {
				m.setting++
			}
		} else if m.group+1 < len(groups) {
			m.group++
			m.setting = 0
		}
	case tcell.KeyHome:
		if m.settingsFocus {
			m.setting = 0
		} else {
			m.group = 0
			m.setting = 0
		}
	case tcell.KeyEnd:
		if m.settingsFocus {
			m.setting = len(fields) - 1
		} else {
			m.group = len(groups) - 1
			m.setting = 0
		}
	case tcell.KeyEnter:
		if !m.settingsFocus {
			m.settingsFocus = true
		} else if m.setting < len(fields) {
			m.editSetting(fields[m.setting])
		}
	case tcell.KeyLeft:
		if m.settingsFocus && m.setting < len(fields) {
			m.cycleSetting(fields[m.setting], -1)
		}
	case tcell.KeyRight:
		if m.settingsFocus && m.setting < len(fields) {
			m.cycleSetting(fields[m.setting], 1)
		}
	case tcell.KeyRune:
		switch event.Rune() {
		case 'j':
			m.settingsJSON(groups[m.group].ID)
		case 'J':
			m.settingsJSON("")
		case ' ':
			if m.settingsFocus && m.setting < len(fields) {
				m.cycleSetting(fields[m.setting], 1)
			}
		case 'r':
			m.confirm(m.tr("Сбросить эту группу?", "Reset this group?", "Осы топты қалпына келтіру керек пе?"), m.tr("Изменения будут применены только после Ctrl+S.", "Changes apply after Ctrl+S.", "Өзгерістер Ctrl+S басылғаннан кейін қолданылады."), func() {
				raw, _ := configValue(config.Default(), groups[m.group].ID)
				_ = m.setSetting(groups[m.group].ID, raw)
			})
		}
	}
	m.dirty = true
}
func configValue(c config.Config, path string) ([]byte, error) {
	if path == "" {
		return json.Marshal(c)
	}
	value := reflect.ValueOf(c)
	for _, part := range strings.Split(path, ".") {
		if value.Kind() != reflect.Struct {
			return nil, fmt.Errorf("параметр %q отсутствует", path)
		}
		found := false
		typ := value.Type()
		for i := 0; i < value.NumField(); i++ {
			name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
			if name == part {
				value = value.Field(i)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("параметр %q отсутствует", path)
		}
	}
	return json.Marshal(value.Interface())
}

var errSettingsExtraJSON = errors.New("ожидается одно JSON-значение")

func strictConfig(data []byte) (config.Config, error) {
	var result config.Config
	result.Reader.Alignment = config.Default().Reader.Alignment
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return result, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			err = errSettingsExtraJSON
		}
		return result, err
	}
	return result, nil
}
func (m *model) setSetting(path string, data []byte) error {
	var next config.Config
	if path == "" {
		value, err := strictConfig(data)
		if err != nil {
			if errors.Is(err, errSettingsExtraJSON) {
				return err
			}
			return fmt.Errorf(m.tr("JSON настроек: %w", "Settings JSON: %w", "Баптаулар JSON: %w"), err)
		}
		next = value
		m.sourcesEdited = true
	} else {
		var check any
		if err := json.Unmarshal(data, &check); err != nil {
			return fmt.Errorf(m.tr("JSON настроек: %w", "Settings JSON: %w", "Баптаулар JSON: %w"), err)
		}
		raw, _ := json.Marshal(m.settings)
		var root map[string]json.RawMessage
		_ = json.Unmarshal(raw, &root)
		parts := strings.SplitN(path, ".", 2)
		if len(parts) == 1 {
			root[parts[0]] = data
		} else {
			var values map[string]json.RawMessage
			if err := json.Unmarshal(root[parts[0]], &values); err != nil {
				return err
			}
			values[parts[1]] = data
			encoded, err := json.Marshal(values)
			if err != nil {
				return err
			}
			root[parts[0]] = encoded
		}
		raw, err := json.Marshal(root)
		if err != nil {
			return err
		}
		next, err = strictConfig(raw)
		if err != nil {
			return fmt.Errorf(m.tr("JSON настроек: %w", "Settings JSON: %w", "Баптаулар JSON: %w"), err)
		}
		if parts[0] == "sources" {
			m.sourcesEdited = true
		}
	}
	m.settings = next
	m.settingsDirty = true
	m.settingsVersion++
	m.dirty = true
	return nil
}
func settingString(c config.Config, f config.Field) string {
	raw, err := configValue(c, f.Path)
	if err != nil {
		return err.Error()
	}
	if f.Type == "string" || f.Type == "select" || f.Type == "password" {
		var value string
		if json.Unmarshal(raw, &value) == nil {
			return value
		}
	}
	return string(raw)
}
func (m *model) cycleSetting(f config.Field, delta int) {
	current := settingString(m.settings, f)
	if f.Type == "boolean" {
		_ = m.setSetting(f.Path, []byte(strconv.FormatBool(current != "true")))
		return
	}
	if len(f.Options) == 0 {
		return
	}
	index := 0
	for i, value := range f.Options {
		if value == current {
			index = i
			break
		}
	}
	index = (index + delta + len(f.Options)) % len(f.Options)
	data, _ := json.Marshal(f.Options[index])
	_ = m.setSetting(f.Path, data)
}
func (m *model) editSetting(f config.Field) {
	if f.Type == "boolean" {
		m.cycleSetting(f, 1)
		return
	}
	if f.Type == "select" {
		var items []choice
		for _, v := range f.Options {
			value := v
			items = append(items, choice{label: m.settingOption(value), action: func() {
				raw, _ := json.Marshal(value)
				if e := m.setSetting(f.Path, raw); e != nil {
					m.failure(e)
				}
			}})
		}
		m.choices(f.Label, f.Path, items)
		return
	}
	value := settingString(m.settings, f)
	help := f.Path + " · " + f.Description
	if f.Restart {
		help += m.tr(" · применяется после перезапуска", " · applied after restart", " · қайта іске қосылғаннан кейін қолданылады")
	}
	if f.Type == "array" || f.Type == "object" {
		var pretty bytes.Buffer
		_ = json.Indent(&pretty, []byte(value), "", "  ")
		m.openEditor(f.Label, help, pretty.String(), func(text string) error {
			if e := m.setSetting(f.Path, []byte(text)); e != nil {
				return e
			}
			m.dialog = nil
			return nil
		})
		return
	}
	inputField := textField("value", f.Label, value, help)
	inputField.secret = f.Type == "password"
	m.openForm(f.Label, []field{inputField}, func(v map[string]string) error {
		var data []byte
		if f.Type == "number" {
			if _, e := strconv.ParseFloat(v["value"], 64); e != nil {
				return errors.New(m.tr("ожидается числовое значение", "a numeric value is required", "сандық мәнді енгізу керек"))
			}
			data = []byte(v["value"])
		} else {
			data, _ = json.Marshal(v["value"])
		}
		if e := m.setSetting(f.Path, data); e != nil {
			return e
		}
		m.dialog = nil
		return nil
	})
}
func (m *model) settingsJSON(group string) {
	raw, e := configValue(m.settings, group)
	if e != nil {
		m.failure(e)
		return
	}
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, raw, "", "  ")
	title := "JSON · " + group
	if group == "" {
		title = m.tr("Полная конфигурация JSON", "Complete JSON configuration", "Толық JSON конфигурациясы")
	}
	m.openEditor(title, m.tr("Ctrl+S — принять в черновик; затем Ctrl+S настроек — сохранить. JSON может содержать секреты.", "Ctrl+S applies the draft; then Ctrl+S in settings saves it. JSON may contain secrets.", "Ctrl+S — жобаға қабылдау, одан кейін баптауларда Ctrl+S — сақтау. JSON құпия деректерді қамтуы мүмкін."), pretty.String(), func(value string) error {
		if e := m.setSetting(group, []byte(value)); e != nil {
			return e
		}
		m.dialog = nil
		m.toast(m.tr("Изменения приняты в черновик; Ctrl+S сохраняет настройки", "Changes added to the draft; Ctrl+S saves settings", "Өзгерістер жобаға қосылды; Ctrl+S баптауларды сақтайды"), false)
		return nil
	})
}
func (m *model) saveSettings() {
	c := cloneConfig(m.settings)
	if err := c.Validate(); err != nil {
		m.failure(err)
		return
	}
	version := m.settingsVersion
	m.mutate(func(context.Context) (any, error) {
		if err := m.app.SaveSettings(c); err != nil {
			return nil, err
		}
		return m.app.Config(), nil
	}, func(m *model, v any, err error) {
		if err != nil {
			m.failure(err)
			return
		}
		m.cfg = v.(config.Config)
		m.sources = m.cfg.Sources
		if m.settingsVersion == version {
			m.settings = cloneConfig(m.cfg)
			m.settingsDirty = false
			m.sourcesEdited = false
		}
		m.toast(m.tr("Настройки сохранены · параметры с ↻ требуют перезапуска", "Settings saved · options marked ↻ require restart", "Баптаулар сақталды · ↻ белгісі бар параметрлер қайта іске қосуды талап етеді"), false)
		m.refreshLibrary()
		m.refreshSources()
	})
}
