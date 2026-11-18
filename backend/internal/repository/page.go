package repository

import (
	"net/http"
	"sort"
	"strconv"
	"time"
)

type Page struct {
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Total    int `json:"total"`
}

func ParsePage(r *http.Request) (page, size int) {
	page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	size, _ = strconv.Atoi(r.URL.Query().Get("page_size"))
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 25
	}
	if size > 200 {
		size = 200
	}
	return
}

// Paginate sorts newest-first by created and slices a page.
func Paginate[T any](items []T, created func(T) time.Time, r *http.Request) ([]T, Page) {
	sort.SliceStable(items, func(i, j int) bool { return created(items[i]).After(created(items[j])) })
	page, size := ParsePage(r)
	total := len(items)
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	return items[start:end], Page{page, size, total}
}
