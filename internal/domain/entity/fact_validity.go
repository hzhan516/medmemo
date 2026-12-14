package entity

import (
	"strings"
	"time"
)

// 到期只决定记录能否当作现值使用，不删除历史，也不代表临床有效期。
const (
	neverExpires   time.Duration = -1
	alwaysReverify time.Duration = 0

	day                  = 24 * time.Hour
	confirmationTTL      = day
	acuteConfirmationTTL = 2 * time.Hour
)

type validityPolicy struct {
	predicates []string // 事实谓词包含任一项即适用
	keywords   []string // 问题包含任一项即视为依赖该数据
	maxAge     time.Duration
	acute      bool
	multi      bool // 可同时存在多条，如用药清单
}

// 顺序即优先级。未列出的类型只作历史记录展示，不自动当作现值。
// ponytail: 依赖判断靠关键词；需要识别间接依赖时改由意图模型给出所需数据项。
var validityPolicies = []validityPolicy{
	{predicates: []string{"过敏"}, keywords: []string{"过敏"}, maxAge: neverExpires, multi: true},
	{predicates: []string{"停用", "曾服用", "患有", "病史", "手术", "接种"}, maxAge: neverExpires, multi: true},
	{predicates: []string{"出生"}, maxAge: neverExpires},
	{predicates: []string{"体重"}, keywords: []string{"体重", "多重", "重量", "几斤", "多少斤", "多少公斤", "BMI", "bmi"}, maxAge: 7 * day},
	{predicates: []string{"身高"}, keywords: []string{"身高", "多高", "BMI", "bmi"}, maxAge: 365 * day},
	{predicates: []string{"年龄"}, keywords: []string{"年龄", "几岁", "多大"}, maxAge: alwaysReverify},
	{predicates: []string{"服用", "用药"}, keywords: []string{"药", "服用"}, maxAge: alwaysReverify, multi: true},
	{predicates: []string{"症状", "疼痛"}, keywords: []string{"症状", "疼", "痛", "不舒服"}, maxAge: alwaysReverify, acute: true, multi: true},
	{predicates: []string{"血压"}, keywords: []string{"血压"}, maxAge: alwaysReverify},
	{predicates: []string{"血糖"}, keywords: []string{"血糖"}, maxAge: alwaysReverify},
	{predicates: []string{"体温"}, keywords: []string{"体温", "发烧", "发热"}, maxAge: alwaysReverify},
	{predicates: []string{"心率", "呼吸频率"}, keywords: []string{"心率", "心跳", "呼吸"}, maxAge: alwaysReverify},
	{predicates: []string{"血氧"}, keywords: []string{"血氧"}, maxAge: alwaysReverify},
	{predicates: []string{"妊娠", "怀孕", "哺乳", "月经"}, keywords: []string{"怀孕", "妊娠", "哺乳", "月经"}, maxAge: alwaysReverify},
	{predicates: []string{"腰围", "体脂"}, keywords: []string{"腰围", "体脂"}, maxAge: 30 * day},
	{predicates: []string{"吸烟", "饮酒", "饮食", "运动"}, keywords: []string{"吸烟", "抽烟", "喝酒", "饮酒", "饮食", "运动"}, maxAge: 30 * day},
}

var (
	historyMarkers = []string{"上次", "之前", "以前", "历史", "当时", "趋势", "记录过"}
	currentMarkers = []string{"现在", "目前", "当前", "此刻", "如今", "今天"}
)

func (f *ExtractedFact) policy() validityPolicy {
	for _, p := range validityPolicies {
		if containsAny(f.Predicate, p.predicates) {
			return p
		}
	}
	return validityPolicy{maxAge: neverExpires}
}

// IsAllergy 判断是否为过敏记录；早期记录没有类别，需看谓词。
func (f *ExtractedFact) IsAllergy() bool {
	return f.FactType == FactTypeAllergy || containsAny(f.Predicate, []string{"过敏"})
}

// StaleAt 判断记录在 now 时是否已不能直接当作现值。测量时间未知视为已过期。
func (f *ExtractedFact) StaleAt(now time.Time) bool {
	switch maxAge := f.policy().maxAge; maxAge {
	case neverExpires:
		return false
	case alwaysReverify:
		return true
	default:
		return f.ObservedAt == nil || now.Sub(*f.ObservedAt) >= maxAge
	}
}

// NeedsConfirmation 判断回答 query 前是否必须先请本人核实本条记录。
// 只在问题依赖该数据时核实；回顾历史按原时点引用，无需核实。
func (f *ExtractedFact) NeedsConfirmation(query string, now time.Time) bool {
	p := f.policy()
	if p.maxAge == neverExpires || !containsAny(query, p.keywords) || AsksHistory(query) {
		return false
	}
	return containsAny(query, currentMarkers) || f.StaleAt(now)
}

// ListsMultipleValues 判断同一谓词是否可同时有多条有效记录。
func (f *ExtractedFact) ListsMultipleValues() bool {
	return f.policy().multi
}

// ConfirmationTTL 返回一次确认的最长免重复询问时间。
func (f *ExtractedFact) ConfirmationTTL() time.Duration {
	if f.policy().acute {
		return acuteConfirmationTTL
	}
	return confirmationTTL
}

// AsksHistory 判断问题是否在回顾过去的记录。
func AsksHistory(query string) bool {
	return containsAny(query, historyMarkers) && !containsAny(query, currentMarkers)
}

func containsAny(s string, parts []string) bool {
	for _, part := range parts {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}
