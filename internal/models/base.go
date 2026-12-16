package models

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/skudra-go/ant"
)

var (
	// ErrOwnerRequired means a clinic or patient has no user.
	ErrOwnerRequired = errors.New("user id is required")

	// ErrIdentityRequired means a user has neither an email nor an external id.
	ErrIdentityRequired = errors.New("email or external id is required")
)

type ModelBase struct {
	CreatedAt   time.Time
	UpdatedAt   time.Time
	fieldErrors map[string]string
}

type Address struct {
	Line1   string `form:"addressLine1"`
	Line2   string `form:"addressLine2"`
	City    string `form:"addressCity"`
	State   string `form:"addressState"`
	Country string `form:"addressCountry"`
	Zip     string `form:"addressZipCode"`
}

func (a Address) FullAddress(sep string) string {
	return a.Line1 + sep + a.Line2 + sep + a.City + ", " + a.State + ", " + a.Country + sep + a.Zip
}

type SocialMedia struct {
	Whatsapp  string `form:"whatsapp"`
	Telegram  string `form:"telegram"`
	Messenger string `form:"messenger"`
	Instagram string `form:"instagram"`
	Facebook  string `form:"facebook"`
}

type NotificationFlags struct {
	EnableNotifications bool `form:"enableNotifications"`
	ViaEmail            bool `form:"viaEmail"`
	ViaSMS              bool `form:"viaSMS"`
	ViaWhatsapp         bool `form:"viaWhatsapp"`
	ViaMessenger        bool `form:"viaMessenger"`
	ViaTelegram         bool `form:"viaTelegram"`
}

func (mb *ModelBase) IsValid() error {
	mb.fieldErrors = make(map[string]string)
	return nil
}

func (mb *ModelBase) FieldErrors() map[string]string {
	if mb.fieldErrors == nil {
		mb.fieldErrors = make(map[string]string)
	}

	return mb.fieldErrors
}

// FieldError returns the error associated to a field, defined by key
func (mb *ModelBase) FieldError(key string) string {
	if len(mb.fieldErrors) == 0 {
		return ""
	}

	return mb.fieldErrors[key]
}

// SetFieldError sets an error for a field, defined by key
func (mb *ModelBase) SetFieldError(key, errStr string) {
	if mb.fieldErrors == nil {
		mb.fieldErrors = make(map[string]string)
	}

	mb.fieldErrors[key] = errStr
}

type Country struct {
	Name         string
	Language     string
	Code         string
	Abbreviation string
	Locale       string
}

func Countries() []Country {
	c := []Country{
		{
			Name:         "United States of America",
			Language:     "English",
			Code:         "US",
			Abbreviation: "USA",
			Locale:       "en_US",
		},
		{
			Name:         "Mexico",
			Language:     "Spanish",
			Code:         "MX",
			Abbreviation: "MEX",
			Locale:       "es_MX",
		},
		{
			Name:         "Canada",
			Language:     "English, French",
			Code:         "CA",
			Abbreviation: "CAN",
			Locale:       "en_CA, fr_CA",
		},
	}

	return c
}

// MinSearchTermLen is the shortest non-blank search term a search runs.
const MinSearchTermLen = 3

// SearchTermTooShort reports whether a non-blank search term has fewer than
// MinSearchTermLen characters.
func SearchTermTooShort(term string) bool {
	return term != "" && utf8.RuneCountInString(term) < MinSearchTermLen
}

// SearchDoc is a row of global_search_docs, the searchable text of a patient
// or clinic keyed by its uid. Triggers keep it in sync; the app only reads it.
type SearchDoc struct {
	ID        int64
	GID       string `ant:"column=gid"`
	Kind      string
	Primary   string
	Secondary string
	Tertiary  string
}

// Configure maps SearchDoc to the global_search_docs table, read only.
func (SearchDoc) Configure(b *ant.ModelBuilder[SearchDoc]) {
	b.View("global_search_docs")
}

// SearchDocs is the shared probe for SearchDoc columns.
var SearchDocs = ant.Fields[SearchDoc]()

// SearchEntry is a row of global_fts, the FTS5 index over global_search_docs;
// its rowid is the SearchDoc ID.
type SearchEntry struct {
	RowID int64 `ant:"column=rowid"`
}

// Configure maps SearchEntry to the global_fts virtual table, read only.
func (SearchEntry) Configure(b *ant.ModelBuilder[SearchEntry]) {
	b.View("global_fts")
	b.NoKey()
}

// SearchEntries is the shared probe for SearchEntry columns.
var SearchEntries = ant.Fields[SearchEntry]()

// globalSearch returns the rows of q whose uid matches term in
// global_search_docs, best match first. term is matched as a literal prefix
// phrase, so FTS5 query syntax in it has no effect; it must not be empty. The
// uid column is that of the model that calls it.
func globalSearch[T any](q *ant.Query[T], uid *string, term string) *ant.Projection[T] {
	d := SearchDocs

	return q.
		JoinOn[SearchDoc](ant.EqCol(&d.GID, uid)).
		JoinOn[SearchEntry](ant.EqCol(&SearchEntries.RowID, &d.ID)).
		Where(ant.SQLCond("global_fts MATCH ?", globalFTSPhrase(term))).
		Order(ant.SQL[float64]("bm25(global_fts, 5, 3, 2)").Asc()).
		Select(func(row *T, _ *SearchDoc, _ *SearchEntry) T { return *row })
}

func globalFTSPhrase(term string) string {
	return "\"" + strings.ReplaceAll(term, "\"", "\"\"") + "\" *"
}
