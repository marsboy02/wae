package main

import (
	"errors"
	"net/http"
	"strings"
)

// Proxy-Status(RFC 9209)는 중간 프록시가 응답에 덧붙이는 헤더다.
//
//	Proxy-Status: corp-gateway; error=http_request_denied; details="blocked by policy"
//
// 값은 RFC 8941 Structured Fields의 List 형식이다. 콤마로 나뉜 멤버마다
// 프록시 이름(token 또는 string)과 ;key=value 형태의 매개변수가 붙는다.
// wae는 그중 error 매개변수만 사용하고, 프록시 이름과 details는 화면에 내보내지 않는다.

// proxyErrorDenied는 "정책이나 설정에 따라 요청을 거부했다"는 RFC 9209의 오류 유형이다.
const proxyErrorDenied = "http_request_denied"

// proxyDenied는 헤더에 형식이 올바른 Proxy-Status가 있고, 그중 하나라도
// http_request_denied를 명시했는지 확인한다. 형식이 깨졌으면 아무것도 믿지 않는다.
func proxyDenied(h http.Header) bool {
	values := h.Values("Proxy-Status")
	if len(values) == 0 {
		return false
	}
	// 같은 헤더가 여러 줄로 오면 콤마로 이어 붙인 하나의 List로 본다 (RFC 8941 4.2).
	errorTypes, err := parseProxyStatus(strings.Join(values, ", "))
	if err != nil {
		return false
	}
	for _, e := range errorTypes {
		if e == proxyErrorDenied {
			return true
		}
	}
	return false
}

// parseProxyStatus는 Proxy-Status 값을 읽어 멤버별 error 매개변수를 돌려준다.
// error가 없는 멤버는 빈 문자열이다. 형식이 하나라도 틀리면 전체를 오류로 처리한다.
func parseProxyStatus(value string) ([]string, error) {
	p := &sfParser{s: strings.Trim(value, " ")}
	if p.eof() {
		return nil, errors.New("empty field")
	}

	var errorTypes []string
	for {
		item, err := p.parseItem()
		if err != nil {
			return nil, err
		}
		// RFC 9209: 멤버는 프록시를 가리키는 token 또는 string이어야 한다.
		if item.kind != sfToken && item.kind != sfString {
			return nil, errors.New("member must be a token or string")
		}
		errType := ""
		if e, ok := item.params["error"]; ok {
			if e.kind != sfToken {
				return nil, errors.New("error parameter must be a token")
			}
			errType = e.value
		}
		errorTypes = append(errorTypes, errType)

		p.skipOWS()
		if p.eof() {
			return errorTypes, nil
		}
		if !p.consume(',') {
			return nil, errors.New("expected comma between members")
		}
		p.skipOWS()
		if p.eof() {
			return nil, errors.New("trailing comma")
		}
	}
}

// sfKind는 Structured Field의 기본 값(bare item) 종류다.
type sfKind int

const (
	sfToken sfKind = iota
	sfString
	sfNumber
	sfBoolean
	sfBytes
)

// sfItem은 기본 값 하나와 그 매개변수다. 매개변수 값에는 매개변수가 없다.
type sfItem struct {
	kind   sfKind
	value  string
	params map[string]sfItem
}

// sfParser는 문자열을 왼쪽부터 한 글자씩 읽는 작은 파서다.
// 위치(i)만 들고 다니면서 parseXxx 메서드가 필요한 만큼 소비한다.
type sfParser struct {
	s string
	i int
}

func (p *sfParser) eof() bool  { return p.i >= len(p.s) }
func (p *sfParser) peek() byte { return p.s[p.i] }

// consume은 다음 글자가 c이면 넘기고 true를 돌려준다.
func (p *sfParser) consume(c byte) bool {
	if !p.eof() && p.peek() == c {
		p.i++
		return true
	}
	return false
}

func (p *sfParser) skipSP() {
	for p.consume(' ') {
	}
}

// skipOWS는 공백과 탭을 건너뛴다 (List 멤버 사이에서만 허용).
func (p *sfParser) skipOWS() {
	for p.consume(' ') || p.consume('\t') {
	}
}

// parseItem은 "기본 값 + 매개변수"를 읽는다. 내부 리스트 "( ... )"는 지원하지 않는다.
func (p *sfParser) parseItem() (sfItem, error) {
	item, err := p.parseBareItem()
	if err != nil {
		return sfItem{}, err
	}
	item.params, err = p.parseParams()
	return item, err
}

// parseParams는 ";key" 또는 ";key=value" 반복을 읽는다. 같은 키는 마지막 값이 이긴다.
func (p *sfParser) parseParams() (map[string]sfItem, error) {
	params := make(map[string]sfItem)
	for p.consume(';') {
		p.skipSP()
		key, err := p.parseKey()
		if err != nil {
			return nil, err
		}
		value := sfItem{kind: sfBoolean, value: "1"} // 값이 없으면 true
		if p.consume('=') {
			if value, err = p.parseBareItem(); err != nil {
				return nil, err
			}
		}
		params[key] = value
	}
	return params, nil
}

// parseKey: 첫 글자는 소문자 또는 '*', 이후는 소문자·숫자·"_-.*".
func (p *sfParser) parseKey() (string, error) {
	start := p.i
	if p.eof() || !(isLower(p.peek()) || p.peek() == '*') {
		return "", errors.New("invalid key")
	}
	for !p.eof() && (isLower(p.peek()) || isDigit(p.peek()) || strings.IndexByte("_-.*", p.peek()) >= 0) {
		p.i++
	}
	return p.s[start:p.i], nil
}

// parseBareItem은 첫 글자를 보고 값의 종류를 정한다.
func (p *sfParser) parseBareItem() (sfItem, error) {
	if p.eof() {
		return sfItem{}, errors.New("unexpected end")
	}
	switch c := p.peek(); {
	case c == '"':
		return p.parseString()
	case c == '-' || isDigit(c):
		return p.parseNumber()
	case c == '?':
		return p.parseBoolean()
	case c == ':':
		return p.parseBytes()
	case isAlpha(c) || c == '*':
		return p.parseToken(), nil
	default:
		return sfItem{}, errors.New("unexpected character")
	}
}

// parseString은 "..." 를 읽는다. 이스케이프는 \" 와 \\ 만 허용한다.
func (p *sfParser) parseString() (sfItem, error) {
	p.i++ // 여는 따옴표
	var b strings.Builder
	for !p.eof() {
		c := p.peek()
		p.i++
		switch {
		case c == '"':
			return sfItem{kind: sfString, value: b.String()}, nil
		case c == '\\':
			if p.eof() || (p.peek() != '"' && p.peek() != '\\') {
				return sfItem{}, errors.New("invalid escape")
			}
			b.WriteByte(p.peek())
			p.i++
		case c < 0x20 || c > 0x7e:
			return sfItem{}, errors.New("invalid string character")
		default:
			b.WriteByte(c)
		}
	}
	return sfItem{}, errors.New("unterminated string")
}

// parseNumber는 정수(-?숫자)나 소수(-?숫자.숫자)를 읽는다.
func (p *sfParser) parseNumber() (sfItem, error) {
	start := p.i
	p.consume('-')
	digits, dot := 0, false
	for !p.eof() {
		c := p.peek()
		if isDigit(c) {
			digits++
		} else if c == '.' && !dot && digits > 0 {
			dot = true
		} else {
			break
		}
		p.i++
	}
	if digits == 0 || p.s[p.i-1] == '.' || digits > 15 {
		return sfItem{}, errors.New("invalid number")
	}
	return sfItem{kind: sfNumber, value: p.s[start:p.i]}, nil
}

// parseBoolean은 ?1 또는 ?0을 읽는다.
func (p *sfParser) parseBoolean() (sfItem, error) {
	p.i++ // '?'
	if p.consume('1') {
		return sfItem{kind: sfBoolean, value: "1"}, nil
	}
	if p.consume('0') {
		return sfItem{kind: sfBoolean, value: "0"}, nil
	}
	return sfItem{}, errors.New("invalid boolean")
}

// parseBytes는 :base64: 를 읽는다. 내용은 쓰지 않으므로 문자 범위만 확인한다.
func (p *sfParser) parseBytes() (sfItem, error) {
	p.i++ // 여는 ':'
	start := p.i
	for !p.eof() && p.peek() != ':' {
		c := p.peek()
		if !isAlpha(c) && !isDigit(c) && c != '+' && c != '/' && c != '=' {
			return sfItem{}, errors.New("invalid byte sequence")
		}
		p.i++
	}
	if !p.consume(':') {
		return sfItem{}, errors.New("unterminated byte sequence")
	}
	return sfItem{kind: sfBytes, value: p.s[start : p.i-1]}, nil
}

// parseToken: 첫 글자는 영문자 또는 '*', 이후는 tchar와 ":" "/".
func (p *sfParser) parseToken() sfItem {
	start := p.i
	p.i++
	for !p.eof() && isTokenChar(p.peek()) {
		p.i++
	}
	return sfItem{kind: sfToken, value: p.s[start:p.i]}
}

func isLower(c byte) bool { return c >= 'a' && c <= 'z' }
func isAlpha(c byte) bool { return isLower(c) || (c >= 'A' && c <= 'Z') }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isTokenChar(c byte) bool {
	return isAlpha(c) || isDigit(c) || strings.IndexByte("!#$%&'*+-.^_`|~:/", c) >= 0
}
