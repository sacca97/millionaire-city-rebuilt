package save

import (
	"embed"

	"mcity/jsn"
)

//go:embed data/*.json
var data embed.FS

func mustLoad(name string) *jsn.Object {
	text, err := data.ReadFile("data/" + name)
	if err != nil {
		panic(err)
	}
	doc, err := jsn.ParseObject(string(text))
	if err != nil {
		panic(name + ": " + err.Error())
	}
	return doc
}

// StarterCompanyValue is the company value of a fresh save.
const StarterCompanyValue = 720_000

type Document struct {
	Tag string
	Doc *jsn.Object
}

// FreshSave is every document of a new game.
func FreshSave(extID string) []Document {
	bundle := mustLoad("starter.json")
	Profile(bundle.Get("universe").(*jsn.Object)).Set("extId", extID)
	var docs []Document
	for _, tag := range bundle.Keys() {
		docs = append(docs, Document{tag, bundle.Get(tag).(*jsn.Object)})
	}
	return docs
}
