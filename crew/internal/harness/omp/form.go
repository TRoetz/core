package omp

import (
	"strings"

	"golang.org/x/net/html"

	"windshift/crew/internal/harness"
)

// parseForm turns the HTML form omp sends for rpc-ui questions into plain
// fields. The Console renders the fields itself and never injects the HTML.
func parseForm(src string) []harness.Field {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return nil
	}
	labels := map[string]string{}
	var fields []harness.Field
	index := map[string]int{}
	add := func(f harness.Field) {
		if f.Name == "" {
			return
		}
		if i, ok := index[f.Name]; ok {
			// Radio groups share a name: collect the options.
			if f.Type == "radio" && len(f.Options) > 0 {
				fields[i].Options = append(fields[i].Options, f.Options...)
			}
			return
		}
		index[f.Name] = len(fields)
		fields = append(fields, f)
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "label":
				if forID := attr(n, "for"); forID != "" {
					labels[forID] = strings.TrimSpace(text(n))
				}
			case "input":
				typ := strings.ToLower(attr(n, "type"))
				switch typ {
				case "hidden", "submit", "button", "reset", "image", "file":
				case "radio":
					add(harness.Field{Name: attr(n, "name"), Label: attr(n, "id"), Type: "radio", Options: []string{attr(n, "value")}, Required: has(n, "required")})
				case "checkbox":
					add(harness.Field{Name: attr(n, "name"), Label: attr(n, "id"), Type: "checkbox", Value: attr(n, "value"), Required: has(n, "required")})
				default:
					add(harness.Field{Name: attr(n, "name"), Label: attr(n, "id"), Type: "text", Value: attr(n, "value"), Required: has(n, "required")})
				}
			case "textarea":
				add(harness.Field{Name: attr(n, "name"), Label: attr(n, "id"), Type: "textarea", Value: text(n), Required: has(n, "required")})
			case "select":
				f := harness.Field{Name: attr(n, "name"), Label: attr(n, "id"), Type: "select", Required: has(n, "required")}
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					collectOptions(c, &f)
				}
				add(f)
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	for i := range fields {
		// Label holds the element id until labels are resolved.
		if l := labels[fields[i].Label]; l != "" {
			fields[i].Label = l
		} else {
			fields[i].Label = fields[i].Name
		}
	}
	return fields
}

func collectOptions(n *html.Node, f *harness.Field) {
	if n.Type == html.ElementNode && n.Data == "option" {
		v := attr(n, "value")
		if v == "" && !has(n, "value") {
			v = strings.TrimSpace(text(n))
		}
		f.Options = append(f.Options, v)
		if has(n, "selected") {
			f.Value = v
		}
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectOptions(c, f)
	}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func has(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func text(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
