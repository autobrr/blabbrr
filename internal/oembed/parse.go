package oembed

import (
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

var ErrEmpty = errors.New("oembed: response has no preview metadata")

type Document struct {
	Name        string
	Title       string
	Description string
	Pictures    []string
	AsImage     bool
}

type payload struct {
	Type         string `json:"type"`
	Title        string `json:"title"`
	AuthorName   string `json:"author_name"`
	ProviderName string `json:"provider_name"`
	Description  string `json:"description"`
	ThumbnailURL string `json:"thumbnail_url"`
	URL          string `json:"url"`
	HTML         string `json:"html"`
}

func Parse(endpoint *url.URL, body []byte) (Document, error) {
	var raw payload
	if err := json.Unmarshal(body, &raw); err != nil {
		return Document{}, err
	}
	kind := strings.ToLower(strings.TrimSpace(raw.Type))
	name := cleanText(raw.ProviderName)
	title := cleanText(raw.Title)
	author := cleanText(raw.AuthorName)
	description := stripHTML(raw.Description)

	if title == "" {
		if quote := blockquoteText(raw.HTML); quote != "" {
			if author != "" {
				title = author
				description = quote
				author = ""
			} else {
				title = quote
			}
		}
	}

	if description == "" && author != "" && !redundantAuthor(title, name, author) {
		description = author
	}

	pictures := collectPictures(endpoint, kind, raw.URL, raw.ThumbnailURL)
	asImage := kind == "photo" && len(pictures) > 0 && (title == "" || isAnimatedPath(pictures[0]))

	if title == "" && len(pictures) == 0 {
		return Document{}, ErrEmpty
	}
	return Document{
		Name:        name,
		Title:       title,
		Description: description,
		Pictures:    pictures,
		AsImage:     asImage,
	}, nil
}

func cleanText(value string) string {
	return strings.TrimSpace(html.UnescapeString(value))
}

func redundantAuthor(title, name, author string) bool {
	if strings.EqualFold(author, title) || strings.EqualFold(author, name) {
		return true
	}
	return strings.HasSuffix(strings.ToLower(title), " by "+strings.ToLower(author))
}

func collectPictures(endpoint *url.URL, kind, direct, thumb string) []string {
	var candidates []string
	if kind == "photo" {
		candidates = []string{direct, thumb}
	} else {
		candidates = []string{thumb}
	}
	var pictures []string
	for _, raw := range candidates {
		resolved := resolvePicture(endpoint, raw)
		if resolved != "" && !slices.Contains(pictures, resolved) {
			pictures = append(pictures, resolved)
		}
	}
	return pictures
}

func resolvePicture(endpoint *url.URL, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var parsed *url.URL
	var err error
	if endpoint != nil {
		parsed, err = endpoint.Parse(raw)
	} else {
		parsed, err = url.Parse(raw)
	}
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return ""
	}
	return parsed.String()
}

func isAnimatedPath(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil {
		return false
	}
	return slices.Contains([]string{".gif", ".webp", ".apng"}, strings.ToLower(path.Ext(parsed.Path)))
}

func blockquoteText(markup string) string {
	if strings.TrimSpace(markup) == "" {
		return ""
	}
	tokens := html.NewTokenizer(strings.NewReader(markup))
	inQuote := 0
	inParagraph := 0
	skip := 0
	var out strings.Builder
	for {
		switch tokens.Next() {
		case html.CommentToken, html.DoctypeToken:
		case html.ErrorToken:
			return strings.TrimSpace(out.String())
		case html.StartTagToken:
			rawName, _ := tokens.TagName()
			switch string(rawName) {
			case "blockquote":
				inQuote++
			case "p":
				if inQuote > 0 {
					inParagraph++
				}
			case "script", "style":
				skip++
			case "br":
				if inQuote > 0 && inParagraph > 0 && skip == 0 {
					out.WriteByte(' ')
				}
			}
		case html.SelfClosingTagToken:
			rawName, _ := tokens.TagName()
			if string(rawName) == "br" && inQuote > 0 && inParagraph > 0 && skip == 0 {
				out.WriteByte(' ')
			}
		case html.EndTagToken:
			rawName, _ := tokens.TagName()
			name := string(rawName)
			switch name {
			case "blockquote":
				if inQuote > 0 {
					inQuote--
				}
				if inQuote == 0 && out.Len() > 0 {
					return strings.TrimSpace(out.String())
				}
			case "p":
				if inParagraph > 0 {
					inParagraph--
				}
				if inQuote > 0 && inParagraph == 0 && out.Len() > 0 {
					return strings.TrimSpace(out.String())
				}
			case "script", "style":
				if skip > 0 {
					skip--
				}
			}
		case html.TextToken:
			if inQuote > 0 && inParagraph > 0 && skip == 0 {
				out.Write(tokens.Text())
			}
		}
	}
}

func stripHTML(markup string) string {
	if strings.TrimSpace(markup) == "" {
		return ""
	}
	tokens := html.NewTokenizer(strings.NewReader(markup))
	skip := 0
	var out strings.Builder
	for {
		switch tokens.Next() {
		case html.CommentToken, html.DoctypeToken:
		case html.ErrorToken:
			return strings.TrimSpace(out.String())
		case html.StartTagToken:
			rawName, _ := tokens.TagName()
			switch string(rawName) {
			case "script", "style":
				skip++
			case "br", "p", "div", "li":
				if skip == 0 {
					out.WriteByte(' ')
				}
			}
		case html.SelfClosingTagToken:
			rawName, _ := tokens.TagName()
			if string(rawName) == "br" && skip == 0 {
				out.WriteByte(' ')
			}
		case html.EndTagToken:
			rawName, _ := tokens.TagName()
			switch string(rawName) {
			case "script", "style":
				if skip > 0 {
					skip--
				}
			case "p", "div", "li":
				if skip == 0 {
					out.WriteByte(' ')
				}
			}
		case html.TextToken:
			if skip == 0 {
				out.Write(tokens.Text())
			}
		}
	}
}
