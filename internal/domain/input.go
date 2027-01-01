package domain

// InputAllocation 表示含缓存的总输入。合并同一观测对象时，缓存补报只改变分配。
type InputAllocation struct {
	Total, Read, Write int64
}

func (a InputAllocation) Merge(b InputAllocation) InputAllocation {
	return InputAllocation{max(a.Total, b.Total), max(a.Read, b.Read), max(a.Write, b.Write)}
}

func (a InputAllocation) Split() (input, read, write int64) {
	total := max(0, a.Total)
	read = min(total, max(0, a.Read))
	write = min(total-read, max(0, a.Write))
	return total - read - write, read, write
}

func Allocation(input, read, write int64) InputAllocation {
	return InputAllocation{CalculateContextTokens(input, read, write, 0), read, write}
}
