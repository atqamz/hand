package lazy

import (
	"regexp"
	"sync"
)

type Regexp struct {
	once    sync.Once
	pattern string
	re      *regexp.Regexp
}

func MustCompile(expr string) *Regexp {
	return &Regexp{pattern: expr}
}

func (r *Regexp) load() *regexp.Regexp {
	r.once.Do(func() {
		r.re = regexp.MustCompile(r.pattern)
	})
	return r.re
}

func (r *Regexp) MatchString(s string) bool {
	return r.load().MatchString(s)
}

func (r *Regexp) FindStringSubmatch(s string) []string {
	return r.load().FindStringSubmatch(s)
}

func (r *Regexp) FindAllStringIndex(s string, n int) [][]int {
	return r.load().FindAllStringIndex(s, n)
}

func (r *Regexp) FindAllStringSubmatch(s string, n int) [][]string {
	return r.load().FindAllStringSubmatch(s, n)
}

func (r *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	return r.load().FindAllStringSubmatchIndex(s, n)
}

func (r *Regexp) ReplaceAllString(src, repl string) string {
	return r.load().ReplaceAllString(src, repl)
}
