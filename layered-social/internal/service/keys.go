package service

import "strconv"

// userCacheKey is the one place a user id becomes a cache key — shared by
// UserService (populating the cache) and PostService (invalidating it),
// so both always compute the same key for the same id.
func userCacheKey(id int64) string {
	return strconv.FormatInt(id, 10)
}
