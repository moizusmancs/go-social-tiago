package handler

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"layered-social/internal/domain"
)

// feedQueryValidation mirrors domain.FeedQuery's constraints so they can
// be checked with struct tags in one call, without adding validate tags
// to the domain type itself (the domain layer shouldn't know about
// wire-format validation).
type feedQueryValidation struct {
	Limit  int      `validate:"gte=1,lte=20"`
	Offset int      `validate:"gte=0"`
	Sort   string   `validate:"oneof=asc desc"`
	Tags   []string `validate:"max=5"`
	Search string   `validate:"max=100"`
}

// parseFeedQuery reads ?limit=&offset=&sort=&tags=&search=&since=&until=
// from the querystring. Malformed limit/offset/since/until are ignored
// rather than rejected (matching the original's lenient parsing) — only
// the *validated* fields (limit range, sort enum, tag count, search
// length) can actually fail the request.
func parseFeedQuery(r *http.Request) (domain.FeedQuery, error) {
	qs := r.URL.Query()

	limit := 20
	if v := qs.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}

	offset := 0
	if v := qs.Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			offset = n
		}
	}

	sort := "desc"
	if v := qs.Get("sort"); v != "" {
		sort = v
	}

	var tags []string
	if v := qs.Get("tags"); v != "" {
		tags = strings.Split(v, ",")
	}

	search := qs.Get("search")

	var since, until *time.Time
	if v := qs.Get("since"); v != "" {
		if t, err := time.Parse(time.DateTime, v); err == nil {
			since = &t
		}
	}
	if v := qs.Get("until"); v != "" {
		if t, err := time.Parse(time.DateTime, v); err == nil {
			until = &t
		}
	}

	if err := validate.Struct(feedQueryValidation{
		Limit: limit, Offset: offset, Sort: sort, Tags: tags, Search: search,
	}); err != nil {
		return domain.FeedQuery{}, err
	}

	return domain.FeedQuery{
		Limit: limit, Offset: offset, Sort: sort, Tags: tags, Search: search, Since: since, Until: until,
	}, nil
}
