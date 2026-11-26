// Korean translations for the knowledge-base / RAG UI added in phase 4.5.
module.exports = {
	navKnowledge: "지식 베이스",
	toastKnowledgeBase: "지식 베이스",
	tabKnowledge: "지식",
	knowledge: {
		title: "지식 베이스",
		description:
			"연결된 에이전트가 공유하는 워크스페이스 라이브러리입니다. 여기에 문서를 업로드한 뒤 에이전트 설정에서 검색을 허용할 베이스를 선택하세요. 에이전트는 연결된 베이스만 읽습니다.",
		newBase: "새 베이스",
		disabled:
			"이 배포에는 지식 베이스 데이터베이스가 설정되어 있지 않아 아직 아무것도 저장할 수 없습니다.",
		loading: "지식 베이스를 불러오는 중…",
		loadFailed: "지식 베이스를 불러오지 못했습니다.",
		empty: {
			title: "아직 지식 베이스가 없습니다",
			description:
				"베이스를 만들고 에이전트가 답변에 사용할 문서를 업로드하세요.",
		},
		counts_one: "문서 {{count}}개 · {{chunks}}개 청크",
		counts_other: "문서 {{count}}개 · {{chunks}}개 청크",
		chunking: "{{size}}토큰 청크, {{overlap}}토큰 겹침.",
		chunkingNote:
			"지금부터 업로드하는 문서에 적용됩니다. 기존 문서에 새 설정을 적용하려면 다시 처리하세요.",
		edit: "베이스 편집",
		delete: "베이스 삭제",
		deleteDialog: {
			title: "지식 베이스를 삭제할까요?",
			description_one:
				"“{{name}}”과 문서 {{count}}개가 삭제되고, 연결된 모든 에이전트가 접근할 수 없게 됩니다. 되돌릴 수 없습니다.",
			description_other:
				"“{{name}}”과 문서 {{count}}개가 삭제되고, 연결된 모든 에이전트가 접근할 수 없게 됩니다. 되돌릴 수 없습니다.",
			cancel: "취소",
			deleting: "삭제 중…",
			confirm: "베이스 삭제",
			error: "지식 베이스를 삭제하지 못했습니다.",
		},
		formDialog: {
			createTitle: "새 지식 베이스",
			createDescription:
				"에이전트가 검색할 문서를 담는 폴더입니다. 청크 설정은 여기에 업로드되는 모든 문서에 적용됩니다.",
			editTitle: "지식 베이스 편집",
			editDescription:
				"베이스 이름을 바꾸거나 내용을 설명하고, 새 문서의 청크 분할 방식을 변경하세요.",
			nameLabel: "이름",
			namePlaceholder: "엔지니어링 핸드북",
			descriptionLabel: "설명",
			descriptionPlaceholder:
				"이 베이스는 무엇을 다루며, 에이전트가 어떤 작업에 사용해야 하나요?",
			chunkSizeLabel: "청크 크기",
			chunkSizeHint: "청크당 토큰 수, {{min}}–{{max}}.",
			chunkOverlapLabel: "청크 겹침",
			chunkOverlapHint: "이웃한 청크가 공유하는 토큰 수이며, 청크 크기보다 작아야 합니다.",
			cancel: "취소",
			save: "저장",
			saving: "저장 중…",
			create: "베이스 만들기",
			nameTaken: "같은 이름의 지식 베이스가 이미 있습니다.",
			invalidName: "이름이 필요하며 최대 200자입니다.",
			invalidChunking:
				"청크 크기는 {{min}}–{{max}}토큰이어야 하고 겹침은 그보다 작아야 합니다.",
			notFound: "이 지식 베이스는 더 이상 존재하지 않습니다.",
			generic: "지식 베이스를 저장하지 못했습니다.",
		},
		documents: {
			title: "문서",
			description:
				"PDF, Word(.docx), HTML, Markdown, 일반 텍스트, CSV, JSON — 각 최대 20MB.",
			upload: "문서 업로드",
			uploading: "업로드 중…",
			dropHint: "여기로 파일을 끌어오거나 선택하세요",
			duplicate: "“{{name}}”은(는) 이미 이 베이스에 있습니다. 두 번 업로드되지 않았습니다.",
			uploadFailed: "“{{name}}”을(를) 업로드하지 못했습니다: {{reason}}",
			uploadFailedGeneric: "업로드에 실패했습니다.",
			uploadTooLarge: "파일이 20MB를 초과합니다.",
			uploadUnsupported: "이 파일 형식은 읽을 수 없습니다.",
			uploadEmpty: "파일에 색인할 텍스트가 없습니다.",
			loading: "문서를 불러오는 중…",
			loadFailed: "문서를 불러오지 못했습니다.",
			empty: {
				title: "아직 문서가 없습니다",
				description: "파일을 업로드하면 몇 초 안에 검색할 수 있게 됩니다.",
			},
			columns: {
				name: "문서",
				status: "상태",
				chunks: "청크",
				actions: "작업",
			},
			status: {
				pending: "대기 중",
				processing: "처리 중",
				ready: "준비됨",
				failed: "실패",
			},
			reprocess: "다시 처리",
			reprocessError: "문서를 다시 처리 대기열에 넣지 못했습니다.",
			delete: "문서 삭제",
			deleteDialog: {
				title: "문서를 삭제할까요?",
				description_one: "“{{name}}”과 청크 {{count}}개가 이 베이스에서 삭제됩니다.",
				description_other: "“{{name}}”과 청크 {{count}}개가 이 베이스에서 삭제됩니다.",
				cancel: "취소",
				deleting: "삭제 중…",
				confirm: "삭제",
				error: "문서를 삭제하지 못했습니다.",
			},
		},
	},
	agentKnowledge: {
		title: "지식과 데이터",
		description:
			"이 에이전트가 검색할 수 있는 지식 베이스입니다. 베이스에는 업로드한 문서가 들어 있고, Paca가 이를 청크로 나누어 의미로 다시 찾아냅니다.",
		manage: "지식 베이스 관리",
		loading: "지식 베이스를 불러오는 중…",
		loadFailed: "지식 베이스를 불러오지 못했습니다. 다시 시도하세요.",
		empty: {
			title: "아직 지식 베이스가 없습니다",
			description:
				"워크스페이스 관리자가 설정 → 지식 베이스에서 문서를 업로드합니다. 베이스가 생기면 여기에서 연결할 수 있습니다.",
		},
		counts_one: "문서 {{count}}개 · {{chunks}}개 청크",
		counts_other: "문서 {{count}}개 · {{chunks}}개 청크",
		bindingNote:
			"에이전트는 연결된 베이스만 검색합니다. 자동 모드에서 Paca는 가장 관련 있는 청크를 프롬프트에 추가하며, 에이전트가 rag_search 도구로 직접 검색할 수도 있습니다.",
		saveFailed: "연결을 저장하지 못했습니다. 다시 시도하세요.",
	},
	threadSources: {
		title_one: "출처({{count}})",
		title_other: "출처({{count}})",
		citation: "출처 {{index}}",
		preview: "{{name}} 미리보기",
		previewDescription: "{{kb}} · 청크 {{chunk}}",
		score: "관련도 {{percent}}%",
		openOriginal: "원본 열기",
		close: "닫기",
	},
};
