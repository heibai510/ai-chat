package server

import (
	"testing"

	"ai-chat-service/pkg/config"
)

func testSemanticNormalizer() *semanticNormalizer {
	return newSemanticNormalizer(config.SemanticNormalizationConfig{
		Enabled: true,
		Groups: []config.SemanticAliasGroup{
			{
				Canonical: "红黑树",
				Aliases: []string{
					"rbtree",
					"rb tree",
					"rb_tree",
					"rb-tree",
					"red black tree",
					"red-black tree",
				},
			},
		},
	})
}

func TestSemanticNormalizerAliases(t *testing.T) {
	normalizer := testSemanticNormalizer()
	testCases := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "紧邻中文", input: "用C语言写rbtree", expected: "用C语言写红黑树"},
		{name: "忽略大小写", input: "用C语言实现RBTree", expected: "用C语言实现红黑树"},
		{name: "下划线别名", input: "实现rb_tree插入", expected: "实现红黑树插入"},
		{name: "连字符别名", input: "解释red-black tree删除", expected: "解释红黑树删除"},
		{name: "空格别名", input: "compare red black tree", expected: "compare 红黑树"},
		{name: "压缩空白", input: "  用C语言\t写  rb tree  ", expected: "用C语言 写 红黑树"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			actual := normalizer.Normalize(testCase.input)
			if actual != testCase.expected {
				t.Fatalf("Normalize(%q)=%q, expected=%q", testCase.input, actual, testCase.expected)
			}
		})
	}
}

func TestSemanticNormalizerAvoidsFalseMatches(t *testing.T) {
	normalizer := testSemanticNormalizer()
	testCases := []string{
		"用C语言写AVL Tree",
		"实现B+ Tree",
		"arbtree_test",
		"普通二叉树",
	}
	for _, input := range testCases {
		if actual := normalizer.Normalize(input); actual != input {
			t.Fatalf("Normalize(%q)=%q, expected unchanged", input, actual)
		}
	}
}

func TestSemanticNormalizerKeepsIntent(t *testing.T) {
	normalizer := testSemanticNormalizer()
	if actual := normalizer.Normalize("解释rbtree删除修复"); actual != "解释红黑树删除修复" {
		t.Fatalf("unexpected normalized question: %q", actual)
	}
}

func TestSemanticNormalizerDisabled(t *testing.T) {
	normalizer := newSemanticNormalizer(config.SemanticNormalizationConfig{Enabled: false})
	input := "  用C语言写rbtree  "
	if actual := normalizer.Normalize(input); actual != input {
		t.Fatalf("disabled normalizer changed text: %q", actual)
	}
}
