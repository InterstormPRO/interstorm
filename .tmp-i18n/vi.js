// Vietnamese translations for the knowledge-base / RAG UI added in phase 4.5.
module.exports = {
	navKnowledge: "Cơ sở tri thức",
	toastKnowledgeBase: "Cơ sở tri thức",
	tabKnowledge: "Tri thức",
	knowledge: {
		title: "Cơ sở tri thức",
		description:
			"Thư viện dùng chung của không gian làm việc cho những agent được liên kết với nó. Tải tài liệu lên ở đây, rồi chọn trong phần cài đặt của agent những cơ sở mà nó được phép tìm kiếm — agent chỉ đọc những cơ sở đã liên kết với nó.",
		newBase: "Cơ sở mới",
		disabled:
			"Bản triển khai này chưa cấu hình cơ sở dữ liệu cho cơ sở tri thức nên chưa thể lưu gì.",
		loading: "Đang tải cơ sở tri thức…",
		loadFailed: "Không tải được cơ sở tri thức.",
		empty: {
			title: "Chưa có cơ sở tri thức nào",
			description:
				"Tạo một cơ sở và tải lên những tài liệu mà agent sẽ dùng để trả lời.",
		},
		counts_one: "{{count}} tài liệu · {{chunks}} đoạn",
		counts_other: "{{count}} tài liệu · {{chunks}} đoạn",
		chunking: "Đoạn {{size}} token, chồng lấn {{overlap}} token.",
		chunkingNote:
			"Áp dụng cho những tài liệu tải lên từ bây giờ. Hãy xử lý lại một tài liệu hiện có để áp dụng cài đặt mới cho nó.",
		edit: "Sửa cơ sở",
		delete: "Xoá cơ sở",
		deleteDialog: {
			title: "Xoá cơ sở tri thức?",
			description_one:
				"“{{name}}” cùng {{count}} tài liệu của nó sẽ bị xoá, và mọi agent đã liên kết sẽ mất quyền truy cập. Không thể hoàn tác.",
			description_other:
				"“{{name}}” cùng {{count}} tài liệu của nó sẽ bị xoá, và mọi agent đã liên kết sẽ mất quyền truy cập. Không thể hoàn tác.",
			cancel: "Huỷ",
			deleting: "Đang xoá…",
			confirm: "Xoá cơ sở",
			error: "Không xoá được cơ sở tri thức.",
		},
		formDialog: {
			createTitle: "Cơ sở tri thức mới",
			createDescription:
				"Một thư mục cho những tài liệu agent tìm kiếm. Cách chia đoạn của cơ sở áp dụng cho mọi tài liệu tải lên đây.",
			editTitle: "Sửa cơ sở tri thức",
			editDescription:
				"Đổi tên cơ sở, mô tả nội dung, hoặc thay đổi cách chia đoạn cho tài liệu mới.",
			nameLabel: "Tên",
			namePlaceholder: "Sổ tay kỹ thuật",
			descriptionLabel: "Mô tả",
			descriptionPlaceholder:
				"Cơ sở này bao gồm những gì và agent nên dùng nó cho việc gì?",
			chunkSizeLabel: "Kích thước đoạn",
			chunkSizeHint: "Số token mỗi đoạn, {{min}}–{{max}}.",
			chunkOverlapLabel: "Chồng lấn đoạn",
			chunkOverlapHint:
				"Số token mà các đoạn liền nhau chia sẻ; nhỏ hơn kích thước đoạn.",
			cancel: "Huỷ",
			save: "Lưu",
			saving: "Đang lưu…",
			create: "Tạo cơ sở",
			nameTaken: "Đã có cơ sở tri thức cùng tên.",
			invalidName: "Cần có tên, tối đa 200 ký tự.",
			invalidChunking:
				"Kích thước đoạn phải trong khoảng {{min}}–{{max}} token và độ chồng lấn phải nhỏ hơn.",
			notFound: "Cơ sở tri thức này không còn tồn tại.",
			generic: "Không lưu được cơ sở tri thức.",
		},
		documents: {
			title: "Tài liệu",
			description:
				"PDF, Word (.docx), HTML, Markdown, văn bản thuần, CSV hoặc JSON — mỗi tệp tối đa 20 MB.",
			upload: "Tải tài liệu lên",
			uploading: "Đang tải lên…",
			dropHint: "Kéo tệp vào đây hoặc chọn tệp",
			duplicate:
				"“{{name}}” đã có trong cơ sở này — không tệp nào bị tải lên hai lần.",
			uploadFailed: "Không tải được “{{name}}”: {{reason}}",
			uploadFailedGeneric: "việc tải lên thất bại.",
			uploadTooLarge: "tệp lớn hơn 20 MB.",
			uploadUnsupported: "không đọc được loại tệp này.",
			uploadEmpty: "tệp không có văn bản để lập chỉ mục.",
			loading: "Đang tải tài liệu…",
			loadFailed: "Không tải được tài liệu.",
			empty: {
				title: "Chưa có tài liệu nào",
				description:
					"Tải một tệp lên và sau vài giây nó sẽ tìm kiếm được.",
			},
			columns: {
				name: "Tài liệu",
				status: "Trạng thái",
				chunks: "Đoạn",
				actions: "Thao tác",
			},
			status: {
				pending: "Đang chờ",
				processing: "Đang xử lý",
				ready: "Sẵn sàng",
				failed: "Thất bại",
			},
			reprocess: "Xử lý lại",
			reprocessError: "Không đưa được tài liệu vào hàng đợi xử lý lại.",
			delete: "Xoá tài liệu",
			deleteDialog: {
				title: "Xoá tài liệu?",
				description_one:
					"“{{name}}” cùng {{count}} đoạn của nó sẽ bị xoá khỏi cơ sở này.",
				description_other:
					"“{{name}}” cùng {{count}} đoạn của nó sẽ bị xoá khỏi cơ sở này.",
				cancel: "Huỷ",
				deleting: "Đang xoá…",
				confirm: "Xoá",
				error: "Không xoá được tài liệu.",
			},
		},
	},
	agentKnowledge: {
		title: "Tri thức và dữ liệu",
		description:
			"Những cơ sở tri thức mà agent này được phép tìm kiếm. Một cơ sở chứa tài liệu đã tải lên, được Paca chia thành các đoạn và tìm lại theo ý nghĩa.",
		manage: "Quản lý cơ sở tri thức",
		loading: "Đang tải cơ sở tri thức…",
		loadFailed: "Không tải được cơ sở tri thức. Vui lòng thử lại.",
		empty: {
			title: "Chưa có cơ sở tri thức nào",
			description:
				"Quản trị viên không gian làm việc tải tài liệu lên trong Cài đặt → Cơ sở tri thức. Khi đã có cơ sở, bạn có thể liên kết nó ở đây.",
		},
		counts_one: "{{count}} tài liệu · {{chunks}} đoạn",
		counts_other: "{{count}} tài liệu · {{chunks}} đoạn",
		bindingNote:
			"Agent chỉ tìm kiếm trong những cơ sở đã liên kết với nó. Ở chế độ tự động, Paca thêm những đoạn liên quan nhất vào prompt; agent cũng có thể tự tìm bằng công cụ rag_search.",
		saveFailed: "Không lưu được liên kết. Vui lòng thử lại.",
	},
	threadSources: {
		title_one: "Nguồn ({{count}})",
		title_other: "Nguồn ({{count}})",
		citation: "Nguồn {{index}}",
		preview: "Xem trước {{name}}",
		previewDescription: "{{kb}} · đoạn {{chunk}}",
		score: "Độ liên quan {{percent}}%",
		openOriginal: "Mở bản gốc",
		close: "Đóng",
	},
};
