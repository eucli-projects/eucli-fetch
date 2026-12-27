package quality

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	sampleLimitRunes    = 16384
	maxControlRatio     = 0.02
	minControlCount     = 4
	maxControlCount     = 16
	maxReplacementRatio = 0.05
	minReplacementCount = 5
	highRepCount        = 32
	highRepRatio        = 0.02
)

// CheckReadable asserts that fetched content is non-empty readable text rather than binary or garbled data.
func CheckReadable(text string) error {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return fmt.Errorf("上游返回正文为空")
	}

	var nulCount, controlCount, repCount, nonWS, sampled int
	for _, r := range text {
		sampled++
		if sampled > sampleLimitRunes {
			break
		}
		if r == 0 {
			nulCount++
			controlCount++
			nonWS++
			continue
		}
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		nonWS++
		if r < 0x20 || r == 0x7f {
			controlCount++
		} else if r == utf8.RuneError {
			repCount++
		}
	}

	if nulCount > 0 {
		return fmt.Errorf("检测到二进制 NUL 字节，响应不是可读正文")
	}
	denom := float64(max(nonWS, 1))
	ctrlRatio := float64(controlCount) / denom
	if controlCount >= maxControlCount || (controlCount >= minControlCount && ctrlRatio >= maxControlRatio) {
		return fmt.Errorf("检测到异常高比例控制字符（%d/%d），疑似二进制或损坏响应", controlCount, nonWS)
	}
	repRatio := float64(repCount) / denom
	if (repCount >= minReplacementCount && repRatio >= maxReplacementRatio) ||
		(repCount >= highRepCount && repRatio >= highRepRatio) {
		return fmt.Errorf("检测到异常高比例编码乱码符 U+FFFD（%d/%d）", repCount, nonWS)
	}
	return nil
}
