# params_schema 编写指南

执行器在 `service.register` 的 `jobs[].params_schema` 中声明任务参数结构。中心按该 schema 校验触发参数 / 默认参数；管理端按同一 schema 渲染可视化表单。

约定分两层：

| 层 | 写什么 | 作用 |
|----|--------|------|
| **契约** | 标准 JSON Schema（`type` / `enum` / `format` / `pattern` / `required` …） | 中心与管理端校验；决定下发值是否合法 |
| **表单** | 厂商扩展 `x-ui` | 只影响管理端控件与展示，**不改变**类型语义 |

`x-ui` 可写在任意 schema 节点上（含根 object）。未知的 JSON Schema 关键字在管理端可能被忽略；含 `oneOf` / `$ref` 等复杂结构的字段会退回 JSON 文本编辑，**仍按 schema 做完整校验**。

---

## 1. 类型与默认控件

判定优先级：`enum` > `const` > `type`。有 `properties` 无 `type` 时按 object；有 `items` 无 `type` 时按 array。

| Schema | 管理端控件 | 下发值 |
|--------|------------|--------|
| `"type": "string"` | 单行输入 | 字符串 |
| `"type": "integer"` / `"number"` | 数字框（可用 `minimum` / `maximum`） | 数字 |
| `"type": "boolean"` | 开关 | `true` / `false` |
| `"enum": [...]`（可同时有 `type`） | 下拉 | enum 中的原值 |
| `"const": ...` | 只读展示 | 固定值 |
| `"type": "object"` + `properties` | 嵌套表单 | 对象 |
| `"type": "array"` + `items` | 列表（增删、上下移） | 数组；空数组直接显示「添加条目」 |
| `"type": "null"` | 「设置为 null」 | `null` |
| `"format": "date"` | 日期选择 | 默认 `YYYY-MM-DD` |
| `"format": "date-time"` | 日期时间选择 | 默认带本地 offset 的 RFC3339 |
| `"format": "time"` | 时间选择 | 默认补本地时区 |
| `oneOf` / `anyOf` / `allOf` / `if` / `$ref` / `prefixItems` / `patternProperties` / `dependentSchemas` / `type` 为数组 | JSON 文本框 | 仍按 schema 校验 |

常用契约字段：`title`（表单 label）、`description`（label 旁圆圈 i 的 tooltip）、`default`、`required`、`additionalProperties`、`minItems` / `maxItems`、`minLength` / `maxLength`、`pattern`、`readOnly`。

### 示例

**字符串 / 多行 / 密码**

```json
"name": { "type": "string", "title": "名称" }

"remark": {
  "type": "string",
  "x-ui": { "widget": "textarea", "props": { "rows": 4, "placeholder": "可选说明" } }
}

"secret": {
  "type": "string",
  "x-ui": { "widget": "password" }
}
```

**整数 / 布尔**

```json
"lookbackDays": { "type": "integer", "minimum": 1, "description": "回溯天数" }
"resetCursor": { "type": "boolean", "default": false }
```

**枚举 + 中文标签**

```json
"dateType": {
  "type": "string",
  "title": "日期类型",
  "enum": ["0", "1", "2"],
  "default": "0",
  "x-ui": {
    "enumLabels": {
      "0": "创建日期",
      "1": "提交日期",
      "2": "ETA"
    }
  }
}
```

`enumLabels` 也可为与 `enum` 等长的字符串数组。

**字符串数组**

```json
"warehouseCodes": {
  "type": "array",
  "items": { "type": "string" },
  "description": "不填则同步全部"
}
```

**对象 + 字段顺序**

```json
{
  "type": "object",
  "x-ui": {
    "propertyOrder": ["warehouseCodes", "dateType", "start", "end"]
  },
  "properties": {
    "warehouseCodes": { "type": "array", "items": { "type": "string" } },
    "dateType": { "type": "string", "enum": ["0", "1"] },
    "start": { "type": "string", "format": "date-time" },
    "end": { "type": "string", "format": "date-time" }
  },
  "additionalProperties": false
}
```

---

## 2. 日期与时间（与 Element Plus 对齐）

**统一写法**：用 JSON Schema `format` 选控件，用 `x-ui.props` 配置展示与下发（同 Element Plus 的 `format` / `value-format`）。

| 配置 | 含义 |
|------|------|
| `format: "date"` / `"date-time"` / `"time"` | 选用对应选择器 |
| `x-ui.props.format` | 面板展示格式（可选） |
| `x-ui.props.valueFormat` | **写入任务参数的字符串格式**（可选） |

### 默认下发（未写 `valueFormat`）

| `format` | 下发示例 |
|----------|----------|
| `date` | `2026-12-11` |
| `date-time` | `2026-12-11T15:05:41.000+08:00`（本地墙钟 + offset，非 UTC 偷换） |
| `time` | 带本地时区的时间串 |

### 自定义下发格式

```json
"start": {
  "type": "string",
  "format": "date-time",
  "description": "时间起点",
  "x-ui": {
    "props": {
      "format": "YYYY-MM-DD HH:mm:ss",
      "valueFormat": "YYYY-MM-DD HH:mm:ss"
    }
  }
}
```

有 `valueFormat` 时：

1. 管理端按该格式原样写入参数（不再强制 RFC3339）。
2. 中心与管理端校验会**忽略**该字段上的 `date` / `time` / `date-time`，避免与自定义串冲突。
3. 若仍要校验字符串形态，请另加 `pattern`，例如：
   `"pattern": "^\\d{4}-\\d{2}-\\d{2} \\d{2}:\\d{2}:\\d{2}$"`。

也可用 `x-ui.widget` 强制控件（如 `"datetime"` / `"date"` / `"time"` / `"datetimerange"` 等），一般有 `format` 时不必再写。

---

## 3. `x-ui` 全量字段

| 键 | 作用 |
|----|------|
| `widget` | 强制控件：`textarea`、`password`、`datetime`、`date`、`time`、`datetimerange`、`daterange`、`timerange`、以及 Element Plus DatePicker 的其它 `type` 名；也可 `"json"` 强制 JSON 编辑 |
| `props` | 透传给控件（见下表白名单） |
| `enumLabels` | 枚举展示文案：`Record<string, string>` 或与 `enum` 对齐的 `string[]` |
| `propertyOrder` | **对象**字段显示顺序（属性名数组）；写在该 object 的 `x-ui` 上 |
| `order` | 单字段排序权重（数字越小越靠前）；未列入 `propertyOrder` 的字段按此排序 |
| `span` | 栅格跨度 1–24，默认 24（整行） |
| `hidden` | 隐藏 |
| `readonly` / `disabled` | 只读 / 禁用 |
| `collapsible` | 预留（折叠） |
| `visibleWhen` | 条件显示，见下 |

### `props` 白名单

会透传到 Element Plus 控件的键：

`placeholder`、`clearable`、`filterable`、`multiple`、`rows`、`maxlength`、`showWordLimit`、`controlsPosition`、`step`、`precision`、`format`、`valueFormat`、`startPlaceholder`、`endPlaceholder`、`rangeSeparator`、`size`、`type`、`showPassword`、`min`、`max`、`style`

其它键会被丢弃；函数值不会下发。

### `visibleWhen`

按**根数据**上的 JSON Pointer 控制显隐：

```json
"x-ui": {
  "visibleWhen": {
    "path": "/dateType",
    "operator": "eq",
    "value": "0"
  }
}
```

| `operator` | 含义 |
|------------|------|
| `eq` | 等于 `value` |
| `ne` | 不等于 `value` |
| `exists` | 路径上有值（可不写 `value`） |

---

## 4. 校验行为摘要

- 注册时：`params_schema` 须为 JSON object，体积上限见中心实现（当前 64KiB）；禁止远程 `$ref`。
- 触发 / 写默认参数时：按 schema 校验；失败拒绝。
- 管理端提交前用同一套规则本地校验。
- 写了 `x-ui.props.valueFormat` 的 `date` / `time` / `date-time` 字段：校验时去掉该 `format` 断言；`pattern` 等其它约束仍生效。
- `additionalProperties: false` 时禁止未声明字段。
- `default` / `const` 会参与表单初始值填充。

---

## 5. 完整示例（增量同步类任务）

```json
{
  "type": "object",
  "x-ui": {
    "propertyOrder": [
      "warehouseCodes",
      "dateType",
      "start",
      "end",
      "lookbackDays",
      "overlapMinutes",
      "resetCursor"
    ]
  },
  "properties": {
    "warehouseCodes": {
      "type": "array",
      "items": { "type": "string" },
      "description": "不填则同步全部"
    },
    "dateType": {
      "type": "string",
      "title": "日期类型",
      "enum": ["0", "1", "5"],
      "default": "5",
      "x-ui": {
        "enumLabels": {
          "0": "创建日期",
          "1": "提交日期",
          "5": "更新时间"
        }
      }
    },
    "start": {
      "type": "string",
      "format": "date-time",
      "description": "时间起点；指定后按范围重跑，不推进水位",
      "x-ui": {
        "props": {
          "format": "YYYY-MM-DD HH:mm:ss",
          "valueFormat": "YYYY-MM-DD HH:mm:ss"
        }
      }
    },
    "end": {
      "type": "string",
      "format": "date-time",
      "description": "时间终点；不填则用当前时间",
      "x-ui": {
        "props": {
          "format": "YYYY-MM-DD HH:mm:ss",
          "valueFormat": "YYYY-MM-DD HH:mm:ss"
        }
      }
    },
    "lookbackDays": {
      "type": "integer",
      "minimum": 1,
      "description": "无水位时向前回溯天数"
    },
    "overlapMinutes": {
      "type": "integer",
      "minimum": 0,
      "description": "有水位时从 cursor 回退的分钟数"
    },
    "resetCursor": {
      "type": "boolean",
      "description": "忽略已保存水位"
    }
  },
  "additionalProperties": false
}
```

---

## 6. 相关文档

- 注册协议字段：[`protocol-websocket-v1.1.md`](./protocol-websocket-v1.1.md)
- Admin API：[`api.md`](./api.md)
