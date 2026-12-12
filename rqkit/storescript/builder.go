package storescript

// Object starts a seeded object, for example Object("exports/a.csv").ContentType("text/csv").Text("id\n1\n").
func Object(key string) Entry { return Entry{Key: key} }

func (e Entry) ContentType(v string) Entry  { e.Type = v; return e }
func (e Entry) CacheControl(v string) Entry { e.CacheCtrl = v; return e }
func (e Entry) Text(s string) Entry         { e.TextBody = &s; return e }
func (e Entry) BodyB64(s string) Entry      { e.Base64 = &s; return e }
