// Japanese translations for the knowledge-base / RAG UI added in phase 4.5.
module.exports = {
	navKnowledge: "ナレッジベース",
	toastKnowledgeBase: "ナレッジベース",
	tabKnowledge: "ナレッジ",
	knowledge: {
		title: "ナレッジベース",
		description:
			"紐付けられたエージェントに共有されるワークスペースのライブラリです。ここで文書をアップロードし、エージェントの設定で検索を許可するベースを選びます。エージェントは紐付いたベースだけを読みます。",
		newBase: "新しいベース",
		disabled:
			"この環境にはナレッジベース用のデータベースが設定されていないため、まだ何も保存できません。",
		loading: "ナレッジベースを読み込み中…",
		loadFailed: "ナレッジベースを読み込めませんでした。",
		empty: {
			title: "ナレッジベースはまだありません",
			description:
				"ベースを作成し、エージェントに回答させたい文書をアップロードしてください。",
		},
		counts_one: "文書 {{count}} 件 · {{chunks}} チャンク",
		counts_other: "文書 {{count}} 件 · {{chunks}} チャンク",
		chunking: "{{size}} トークンのチャンク、{{overlap}} トークンの重複。",
		chunkingNote:
			"これ以降にアップロードする文書に適用されます。既存の文書に新しい設定を適用するには再処理してください。",
		edit: "ベースを編集",
		delete: "ベースを削除",
		deleteDialog: {
			title: "ナレッジベースを削除しますか？",
			description_one:
				"「{{name}}」とその文書 {{count}} 件が削除され、紐付いたすべてのエージェントがアクセスできなくなります。元に戻せません。",
			description_other:
				"「{{name}}」とその文書 {{count}} 件が削除され、紐付いたすべてのエージェントがアクセスできなくなります。元に戻せません。",
			cancel: "キャンセル",
			deleting: "削除中…",
			confirm: "ベースを削除",
			error: "ナレッジベースを削除できませんでした。",
		},
		formDialog: {
			createTitle: "新しいナレッジベース",
			createDescription:
				"エージェントが検索する文書のフォルダーです。チャンク分割の設定は、ここにアップロードされるすべての文書に適用されます。",
			editTitle: "ナレッジベースを編集",
			editDescription:
				"ベースの名前や内容の説明を変えたり、新しい文書のチャンク分割方法を変更したりできます。",
			nameLabel: "名前",
			namePlaceholder: "エンジニアリングハンドブック",
			descriptionLabel: "説明",
			descriptionPlaceholder:
				"このベースは何を扱い、どのような作業でエージェントに使わせるべきですか？",
			chunkSizeLabel: "チャンクサイズ",
			chunkSizeHint: "1 チャンクあたりのトークン数、{{min}}〜{{max}}。",
			chunkOverlapLabel: "チャンクの重複",
			chunkOverlapHint:
				"隣接するチャンクで共有するトークン数。チャンクサイズより小さくします。",
			cancel: "キャンセル",
			save: "保存",
			saving: "保存中…",
			create: "ベースを作成",
			nameTaken: "同じ名前のナレッジベースがすでにあります。",
			invalidName: "名前は必須で、200 文字までです。",
			invalidChunking:
				"チャンクサイズは {{min}}〜{{max}} トークン、重複はそれより小さくしてください。",
			notFound: "このナレッジベースはすでに存在しません。",
			generic: "ナレッジベースを保存できませんでした。",
		},
		documents: {
			title: "文書",
			description:
				"PDF、Word（.docx）、HTML、Markdown、プレーンテキスト、CSV、JSON — 各 20 MB まで。",
			upload: "文書をアップロード",
			uploading: "アップロード中…",
			dropHint: "ここにファイルをドラッグするか、選択してください",
			duplicate:
				"「{{name}}」はすでにこのベースにあります。二重にはアップロードされていません。",
			uploadFailed: "「{{name}}」をアップロードできませんでした: {{reason}}",
			uploadFailedGeneric: "アップロードに失敗しました。",
			uploadTooLarge: "ファイルが 20 MB を超えています。",
			uploadUnsupported: "この種類のファイルは読み取れません。",
			uploadEmpty: "ファイルに索引付けできるテキストがありません。",
			loading: "文書を読み込み中…",
			loadFailed: "文書を読み込めませんでした。",
			empty: {
				title: "文書はまだありません",
				description:
					"ファイルをアップロードすると、数秒で検索できるようになります。",
			},
			columns: {
				name: "文書",
				status: "状態",
				chunks: "チャンク",
				actions: "操作",
			},
			status: {
				pending: "待機中",
				processing: "処理中",
				ready: "準備完了",
				failed: "失敗",
			},
			reprocess: "再処理",
			reprocessError: "文書を再処理のキューに入れられませんでした。",
			delete: "文書を削除",
			deleteDialog: {
				title: "文書を削除しますか？",
				description_one:
					"「{{name}}」とその {{count}} チャンクがこのベースから削除されます。",
				description_other:
					"「{{name}}」とその {{count}} チャンクがこのベースから削除されます。",
				cancel: "キャンセル",
				deleting: "削除中…",
				confirm: "削除",
				error: "文書を削除できませんでした。",
			},
		},
	},
	agentKnowledge: {
		title: "ナレッジとデータ",
		description:
			"このエージェントが検索できるナレッジベースです。ベースにはアップロードされた文書が入り、Paca がチャンクに分割して意味で見つけ直します。",
		manage: "ナレッジベースを管理",
		loading: "ナレッジベースを読み込み中…",
		loadFailed: "ナレッジベースを読み込めませんでした。もう一度お試しください。",
		empty: {
			title: "ナレッジベースはまだありません",
			description:
				"ワークスペースの管理者が「設定 → ナレッジベース」で文書をアップロードします。ベースができると、ここで紐付けられます。",
		},
		counts_one: "文書 {{count}} 件 · {{chunks}} チャンク",
		counts_other: "文書 {{count}} 件 · {{chunks}} チャンク",
		bindingNote:
			"エージェントは紐付いたベースだけを検索します。自動モードでは Paca が特に関連するチャンクをプロンプトに追加し、エージェント自身が rag_search ツールで検索することもできます。",
		saveFailed: "紐付けを保存できませんでした。もう一度お試しください。",
	},
	threadSources: {
		title_one: "出典（{{count}}）",
		title_other: "出典（{{count}}）",
		citation: "出典 {{index}}",
		preview: "{{name}} をプレビュー",
		previewDescription: "{{kb}} · チャンク {{chunk}}",
		score: "関連度 {{percent}}%",
		openOriginal: "元を開く",
		close: "閉じる",
	},
};
