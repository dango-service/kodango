package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// RawToken retains original namespace prefixes. Encoding the resolved names
// again can change OPF attributes or prefixes used inside metadata values.
type xmlPart struct {
	Element *xmlElement
	Token   xml.Token
}
type xmlElement struct {
	Name  xml.Name
	Attrs []xml.Attr
	Parts []xmlPart
}
type xmlDocument struct {
	Parts []xmlPart
}

func parseXML(data []byte) (*xmlDocument, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	doc := &xmlDocument{}
	stack := []*xmlElement{}
	roots := 0
	for {
		token, err := decoder.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		var part xmlPart
		switch token := token.(type) {
		case xml.StartElement:
			node := &xmlElement{Name: token.Name, Attrs: append([]xml.Attr(nil), token.Attr...)}
			part.Element = node
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1].Name != token.Name {
				return nil, fmt.Errorf("mismatched XML closing element")
			}
			stack = stack[:len(stack)-1]
			continue
		default:
			part.Token = xml.CopyToken(token)
		}
		if len(stack) == 0 {
			doc.Parts = append(doc.Parts, part)
			if part.Element != nil {
				roots++
			}
		} else {
			node := stack[len(stack)-1]
			node.Parts = append(node.Parts, part)
		}
		if part.Element != nil {
			stack = append(stack, part.Element)
		}
	}
	if roots != 1 || len(stack) != 0 {
		return nil, fmt.Errorf("XML must contain one complete root")
	}
	return doc, nil
}

func (d *xmlDocument) root() *xmlElement {
	for _, part := range d.Parts {
		if part.Element != nil {
			return part.Element
		}
	}
	return nil
}
func (n *xmlElement) children(local string) []*xmlElement {
	var result []*xmlElement
	for _, part := range n.Parts {
		if part.Element != nil && part.Element.Name.Local == local {
			result = append(result, part.Element)
		}
	}
	return result
}
func (n *xmlElement) attr(local string) string {
	for _, attr := range n.Attrs {
		if attr.Name.Local == local {
			return attr.Value
		}
	}
	return ""
}
func (n *xmlElement) setAttr(prefix, local, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name == (xml.Name{Space: prefix, Local: local}) {
			n.Attrs[i].Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, xml.Attr{Name: xml.Name{Space: prefix, Local: local}, Value: value})
}
func (n *xmlElement) text() string {
	var value strings.Builder
	for _, part := range n.Parts {
		if text, ok := part.Token.(xml.CharData); ok {
			value.Write(text)
		}
	}
	return value.String()
}
func (n *xmlElement) setText(value string) { n.Parts = []xmlPart{{Token: xml.CharData(value)}} }
func (n *xmlElement) add(prefix, local, text string) *xmlElement {
	node := &xmlElement{Name: xml.Name{Space: prefix, Local: local}}
	if text != "" {
		node.setText(text)
	}
	n.Parts = append(n.Parts, xmlPart{Element: node})
	return node
}
func (n *xmlElement) setField(local, text string) {
	nodes := n.children(local)
	if len(nodes) > 0 {
		nodes[0].setText(text)
	} else {
		n.add("", local, text)
	}
}
func (n *xmlElement) remove(target *xmlElement) {
	for i, part := range n.Parts {
		if part.Element == target {
			n.Parts = append(n.Parts[:i], n.Parts[i+1:]...)
			return
		}
	}
}
func qualified(name xml.Name) string {
	if name.Space != "" {
		return name.Space + ":" + name.Local
	}
	return name.Local
}
func writeXML(parts []xmlPart, out *bytes.Buffer) {
	for _, part := range parts {
		if node := part.Element; node != nil {
			out.WriteString("<" + qualified(node.Name))
			for _, attr := range node.Attrs {
				out.WriteString(" " + qualified(attr.Name) + `="`)
				_ = xml.EscapeText(out, []byte(attr.Value))
				out.WriteString(`"`)
			}
			out.WriteByte('>')
			writeXML(node.Parts, out)
			out.WriteString("</" + qualified(node.Name) + ">")
			continue
		}
		switch token := part.Token.(type) {
		case xml.CharData:
			_ = xml.EscapeText(out, token)
		case xml.Comment:
			out.WriteString("<!--" + string(token) + "-->")
		case xml.Directive:
			out.WriteString("<!" + string(token) + ">")
		case xml.ProcInst:
			out.WriteString("<?" + token.Target + " " + string(token.Inst) + "?>")
		}
	}
}
func (d *xmlDocument) bytes() []byte {
	var out bytes.Buffer
	writeXML(d.Parts, &out)
	return out.Bytes()
}
