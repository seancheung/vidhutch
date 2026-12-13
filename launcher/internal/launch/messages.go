package launch

import (
	"embed"
	"encoding/json"
	"log"
	"strings"
)

//go:embed locales/*.json
var files embed.FS

func messages(lang string) map[string]string {
	b, err := files.ReadFile("locales/" + lang + ".json")
	if err != nil {
		panic(err)
	}
	var m map[string]string
	if err = json.Unmarshal(b, &m); err != nil {
		panic(err)
	}
	return m
}

var locales = map[string]map[string]string{"en": messages("en"), "zh-CN": messages("zh-CN")}

func Language(saved string, preferences ...string) string {
	if locales[saved] != nil {
		return saved
	}
	for _, system := range preferences {
		system = strings.ToLower(system)
		switch {
		case system == "en" || strings.HasPrefix(system, "en-"):
			return "en"
		case system == "zh" || system == "zh-cn" || system == "zh-sg" || system == "zh-hans" || strings.HasPrefix(system, "zh-hans-"):
			return "zh-CN"
		}
	}
	return "en"
}

func Text(language, key string, pairs ...string) string {
	value := locales[language][key]
	if value == "" {
		log.Printf("missing translation %s.%s", language, key)
		value = locales["en"][key]
		if value == "" {
			value = locales[language]["generic"]
			if value == "" {
				value = locales["en"]["generic"]
			}
		}
	}
	if len(pairs) > 0 {
		args := make([]string, 0, len(pairs))
		for i := 0; i+1 < len(pairs); i += 2 {
			args = append(args, "{"+pairs[i]+"}", pairs[i+1])
		}
		return strings.NewReplacer(args...).Replace(value)
	}
	return value
}
