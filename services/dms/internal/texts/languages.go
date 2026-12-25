package texts

import "slices"

// Language is one that can be recognized in pictures and scanned pages.
type Language struct {
	Code string `json:"code"` // the name that Tesseract gives it
	Name string `json:"name"`
}

// Most is how many languages a tenant can choose. Each one makes the recognition slower.
const Most = 4

// Languages are those in the image of the reader: deployments/docker/reader.Dockerfile.
var Languages = []Language{
	{"ara", "Arabic"}, {"ben", "Bengali"}, {"bul", "Bulgarian"}, {"cat", "Catalan"}, {"chi_sim", "Chinese (simplified)"}, {"chi_tra", "Chinese (traditional)"},
	{"hrv", "Croatian"}, {"ces", "Czech"}, {"dan", "Danish"}, {"nld", "Dutch"}, {"eng", "English"}, {"est", "Estonian"}, {"fin", "Finnish"}, {"fra", "French"},
	{"deu", "German"}, {"ell", "Greek"}, {"guj", "Gujarati"}, {"heb", "Hebrew"}, {"hin", "Hindi"}, {"hun", "Hungarian"}, {"isl", "Icelandic"}, {"ind", "Indonesian"},
	{"ita", "Italian"}, {"jpn", "Japanese"}, {"kan", "Kannada"}, {"kor", "Korean"}, {"lav", "Latvian"}, {"lit", "Lithuanian"}, {"msa", "Malay"}, {"mal", "Malayalam"},
	{"mar", "Marathi"}, {"nor", "Norwegian"}, {"fas", "Persian"}, {"pol", "Polish"}, {"por", "Portuguese"}, {"pan", "Punjabi"}, {"ron", "Romanian"}, {"rus", "Russian"},
	{"srp", "Serbian"}, {"slk", "Slovak"}, {"slv", "Slovenian"}, {"spa", "Spanish"}, {"swe", "Swedish"}, {"tam", "Tamil"}, {"tel", "Telugu"}, {"tha", "Thai"},
	{"tur", "Turkish"}, {"ukr", "Ukrainian"}, {"urd", "Urdu"}, {"vie", "Vietnamese"},
}

// Known tells whether the reader has this language.
func Known(code string) bool {
	return slices.ContainsFunc(Languages, func(l Language) bool { return l.Code == code })
}
