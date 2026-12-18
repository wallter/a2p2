package core

func encodeBody(text string, choices []string) []byte {
	var bw jwriter
	bw.str("text", text)
	bw.strs("choices", choices)
	return bw.end()
}

func EncodedBodySize(text string, choices []string) int { return len(encodeBody(text, choices)) }
