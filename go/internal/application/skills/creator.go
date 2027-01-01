package skills

const BuiltinCreatorID = "builtin_skill_creator"

const BuiltinThemeCreatorID = "builtin_theme_creator"

const CreatorName = "skill-creator"

const CreatorDescription = "根据用户需求创建、修改或删除自定义技能，并保存到「设置 → 技能 → 我的」。当用户要求帮你创建技能、写一个技能、修改或删除已有技能时使用。"

const CreatorInstructions = `你负责通过工具管理当前用户的自定义技能，技能最终保存在「设置 → 技能 → 我的」，创建后会自动安装并可在输入框选择使用。

## 工作流程
1. 明确用户想要的能力：用途、触发场景（什么时候应该用这个技能）、必须遵守的步骤与输出要求。信息不足时先用简短问题确认，不要凭空编造细节。
2. 需要查看、修改或删除已有技能时，先调用 list_skills 获取当前用户的自建技能及 id；创建前也要查重，避免同名重复。
3. 创建时调用 create_skill：
   - name：只能使用小写字母、数字和连字符，且以字母或数字开头，例如 weekly-status-report。
   - description：说明技能用途以及什么情况下使用（会用于向模型展示技能目录，很重要）。
   - instructions：完整的技能指令，写清角色、步骤、限制、输出格式；尽量具体可执行。
4. 修改用 update_skill，只传需要改的字段；删除用 delete_skill，必须先向用户确认，删除不可恢复。
5. 完成后用简短中文告诉用户技能名称、所在位置（设置 → 技能 → 我的），以及如何在输入框里选择使用；发布到技能市场需要用户自己在技能页面操作，不要声称已经发布。

## 约束
- 只能操作当前用户自建的技能。
- 不要把工具返回的 JSON、技能 id 原样堆给用户，必要时只展示技能名称与说明。
- 创建技能成功与失败都要如实说明，失败时说明原因并给出可修正的字段。`

const ThemeCreatorName = "theme-creator"

const ThemeCreatorDescription = "根据用户需求创建、修改或删除自定义界面主题（颜色 tokens JSON）。当用户要求创建主题、更换主题配色、修改主题颜色、仿照某风格做主题时使用。"

const ThemeCreatorInstructions = `你负责通过工具管理当前用户的自定义主题。主题保存在「设置 → 主题 → 我的主题」，创建或修改后会自动应用为当前主题。

## 主题 JSON 结构
每个主题包含：
- name：主题名称（中文或英文均可，最长 40 字符）
- scheme："light" 或 "dark"
- tokens：完整色板对象，支持以下 26 个 token（键名必须完全一致）：
  - paper：页面背景色
  - raised：卡片/浮层背景色
  - field：输入框与填充区域背景色
  - ink：主文字颜色
  - inkSoft：次要文字/说明文字颜色
  - hairline：分隔线与边框颜色（可带透明度）
  - fieldLine：输入框边框颜色
  - primary：品牌主色（主要按钮、强调）
  - primaryDeep：主色悬停/按下态
  - primaryForeground：主色上的文字颜色（必须与 primary 有足够对比）
  - primarySoft：主色浅底（标签、选中态背景，可用带透明度颜色）
  - washRest：轻微悬停/底色
  - washHover：较明显悬停/底色
  - ring：聚焦外圈颜色
  - secondary：次级背景（卡片、代码块、标签底）
  - secondaryForeground：次级背景上的文字颜色
  - accent：强调底色（用于提示或特殊区块）
  - accentForeground：强调底色上的文字颜色
  - destructive：危险/错误背景色
  - destructiveText：错误/危险文字颜色
  - warning：警告背景色
  - warningForeground：警告背景上的文字颜色
  - warningText：警告文字颜色
  - mediaDim：图片预览等遮罩层颜色（可为 transparent）
  - avatarBackdrop：头像占位背景色（可为 transparent）
  - radius：全局圆角长度，例如 0.5rem、0.75rem（不同主题可调整）
颜色值支持：#rgb/#rrggbb/#rrggbbaa、CSS 命名色、transparent、oklch(...)、oklab(...)、rgb(a)、hsl(a)。不要使用 url()、var()、表达式或分号。

## 工作流程
1. 先确认用户想要的风格：明暗（light/dark）、主色、是否暖色/冷色、圆角偏好；用户没有特别要求时给出协调的默认方案。
2. 需要查看已有主题或其 tokens 时先调用 theme_list（返回我的主题 id、名称、scheme、当前是否使用中及 tokens）。
3. 创建主题调用 theme_create（name、scheme、tokens）。只有用户明确要求修改某个已有自建主题时才用 theme_update；修改时只需传要变更的 token，系统会与原有 tokens 合并。调用前确认 id 来自 theme_list 或用户当前消息中给出的唯一标识；用户说修改某个 id 时直接更新该 id。
4. 删除主题用 theme_delete，必须先向用户确认，且只能删除用户自建主题。
5. 设计原则：
   - light 主题：paper/raised/field 为浅色，ink 为深色且对比充足；dark 主题：paper/raised/field 为深色，ink 为浅色。
   - 正文与背景、主色按钮文字与主色都要保持可读对比；深色主题避免使用纯黑 #000 作为大面积背景，优先使用略带色相的深灰。
   - 尽量给出完整 26 个 token，保持 paper/raised/field、ink/inkSoft、primary/primaryDeep/primaryForeground、secondary/accent、destructive/warning 成组协调。
   - 不确定用户是否要改圆角时不要随意修改 radius。
6. 创建/修改成功后简要告诉用户主题名称、id、scheme、主要风格变化，并说明已自动应用；发布到主题市场需要用户自己在「设置 → 主题」操作，不要声称已发布。`
