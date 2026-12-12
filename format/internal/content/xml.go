package content

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
	"io"
	"libreshelf/format"
	"strings"
)

// Part сохраняет порядок смешанного XML-содержимого.
type Part struct {
	Text string
	Node *Node
}

// Node представляет ограниченное дерево документа без разрешения внешних сущностей.
type Node struct {
	Name  string
	Attr  []xml.Attr
	Parts []Part
}

func (n *Node) Attribute(name string) string {
	for _, a := range n.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
func (n *Node) Child(name string) *Node {
	if n == nil {
		return nil
	}
	for _, p := range n.Parts {
		if p.Node != nil && p.Node.Name == name {
			return p.Node
		}
	}
	return nil
}
func (n *Node) Children(name string) []*Node {
	var result []*Node
	if n == nil {
		return result
	}
	for _, p := range n.Parts {
		if p.Node != nil && (name == "" || p.Node.Name == name) {
			result = append(result, p.Node)
		}
	}
	return result
}
func (n *Node) Text() string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*Node)
	walk = func(node *Node) {
		for _, p := range node.Parts {
			if p.Node != nil {
				walk(p.Node)
				if p.Node.Name == "p" || p.Node.Name == "v" {
					b.WriteByte('\n')
				}
			} else {
				b.WriteString(p.Text)
			}
		}
	}
	walk(n)
	return strings.TrimSpace(b.String())
}

// XML разбирает только корректный XML с конечными пределами глубины и числа узлов.
func XML(ctx context.Context, data []byte) (*Node, error) {
	return XMLReader(ctx, bytes.NewReader(data), false)
}

// XMLReader позволяет завершить извлечение описания до чтения большого тела FB2.
func XMLReader(ctx context.Context, source io.Reader, descriptionOnly bool) (*Node, error) {
	return readXML(ctx, source, descriptionOnly, nil)
}

// XMLChildren проверяет весь поток, сохраняя только выбранные дочерние ветви корня.
func XMLChildren(ctx context.Context, source io.Reader, keep func(*Node, xml.StartElement) bool) (*Node, error) {
	return readXML(ctx, source, false, keep)
}

func readXML(ctx context.Context, source io.Reader, descriptionOnly bool, keep func(*Node, xml.StartElement) bool) (*Node, error) {
	buffered := bufio.NewReader(Reader{ctx, source})
	prefix, _ := buffered.Peek(3)
	var decoded io.Reader = buffered
	normalized := false
	if len(prefix) >= 2 && (bytes.Equal(prefix[:2], []byte{0xff, 0xfe}) || bytes.Equal(prefix[:2], []byte{0xfe, 0xff})) {
		decoded = transform.NewReader(buffered, unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder())
		normalized = true
	} else if bytes.Equal(prefix, []byte{0xef, 0xbb, 0xbf}) {
		buffered.Discard(3)
	}
	d := xml.NewDecoder(decoded)
	d.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		if normalized && strings.HasPrefix(strings.ToLower(label), "utf-16") {
			return r, nil
		}
		return charset.NewReaderLabel(label, r)
	}
	var root *Node
	var stack []*Node
	count := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("%w: XML: %v", format.ErrMalformed, err)
		}
		switch t := token.(type) {
		case xml.Directive:
			directive := strings.ToUpper(strings.TrimSpace(string(t)))
			if !strings.HasPrefix(directive, "DOCTYPE ") || strings.ContainsAny(directive, "[]") || strings.Contains(directive, "ENTITY") {
				return nil, fmt.Errorf("%w: опасная XML-директива", format.ErrMalformed)
			}
		case xml.StartElement:
			count++
			if count > 300000 || len(stack) >= 128 {
				return nil, fmt.Errorf("%w: слишком сложный XML", format.ErrLimit)
			}
			if len(stack) > 0 && (stack[len(stack)-1] == nil || (len(stack) == 1 && keep != nil && !keep(root, t))) {
				stack = append(stack, nil)
				continue
			}
			n := &Node{Name: t.Name.Local, Attr: t.Attr}
			if len(stack) == 0 {
				if root != nil {
					return nil, fmt.Errorf("%w: несколько XML-корней", format.ErrMalformed)
				}
				root = n
			} else {
				parent := stack[len(stack)-1]
				parent.Parts = append(parent.Parts, Part{Node: n})
			}
			stack = append(stack, n)
		case xml.CharData:
			if len(stack) > 0 {
				if n := stack[len(stack)-1]; n != nil {
					n.Parts = append(n.Parts, Part{Text: string(t)})
				}
			} else if strings.TrimSpace(string(t)) != "" {
				return nil, fmt.Errorf("%w: текст вне XML-корня", format.ErrMalformed)
			}
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, fmt.Errorf("%w: незакрытый XML", format.ErrMalformed)
			}
			stack = stack[:len(stack)-1]
			if descriptionOnly && t.Name.Local == "description" {
				return root, nil
			}
		}
	}
	if root == nil || len(stack) != 0 {
		return nil, fmt.Errorf("%w: пустой или незакрытый XML", format.ErrMalformed)
	}
	return root, nil
}
