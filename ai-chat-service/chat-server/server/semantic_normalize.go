package server

import (
	"regexp"
	"sort"
	"strings"

	"ai-chat-service/pkg/config"
)

// semanticAliasRule保存一条已经编译好的术语替换规则。
type semanticAliasRule struct {
	canonical string
	alias     string
	pattern   *regexp.Regexp
}

// semanticNormalizer负责在请求cached-api之前统一领域术语。
// 原始问题仍用于展示，归一化结果用于下游语义检索。
type semanticNormalizer struct {
	enabled bool
	rules   []semanticAliasRule
}

var semanticWhitespace = regexp.MustCompile(`[[:space:]]+`)

// newSemanticNormalizer在服务启动时编译一次规则，避免请求路径重复编译正则。
func newSemanticNormalizer(cnf config.SemanticNormalizationConfig) *semanticNormalizer {
	normalizer := &semanticNormalizer{enabled: cnf.Enabled}
	if !cnf.Enabled {
		return normalizer
	}

	seenAliases := make(map[string]struct{})
	for _, group := range cnf.Groups {
		canonical := strings.TrimSpace(group.Canonical)
		if canonical == "" {
			continue
		}
		for _, configuredAlias := range group.Aliases {
			alias := strings.TrimSpace(configuredAlias)
			if alias == "" || strings.EqualFold(alias, canonical) {
				continue
			}
			aliasKey := strings.ToLower(alias)
			if _, exists := seenAliases[aliasKey]; exists {
				continue
			}
			seenAliases[aliasKey] = struct{}{}
			normalizer.rules = append(normalizer.rules, semanticAliasRule{
				canonical: canonical,
				alias:     alias,
			})
		}
	}

	// 长别名优先，避免短词抢先替换长术语。
	sort.SliceStable(normalizer.rules, func(left, right int) bool {
		return len(normalizer.rules[left].alias) > len(normalizer.rules[right].alias)
	})
	for index := range normalizer.rules {
		aliasPattern := regexp.QuoteMeta(normalizer.rules[index].alias)
		// 当前词典中的英文术语以字母或数字开头、结尾，使用单词边界
		// 可以避免把rbtree错误替换到arbtree_test等标识符内部。
		normalizer.rules[index].pattern = regexp.MustCompile(
			`(?i)\b` + aliasPattern + `\b`,
		)
	}
	return normalizer
}

// Normalize返回发送给cached-api进行问答检索的问题文本。
// 禁用归一化时原样返回，启用时替换别名并压缩多余空白。
func (normalizer *semanticNormalizer) Normalize(question string) string {
	if normalizer == nil || !normalizer.enabled {
		return question
	}

	normalized := strings.TrimSpace(question)
	normalized = semanticWhitespace.ReplaceAllString(normalized, " ")
	for _, rule := range normalizer.rules {
		normalized = rule.pattern.ReplaceAllStringFunc(
			normalized,
			func(string) string { return rule.canonical },
		)
	}
	return strings.TrimSpace(normalized)
}
