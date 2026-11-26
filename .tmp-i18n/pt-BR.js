// Brazilian Portuguese translations for the knowledge-base / RAG UI (phase 4.5).
module.exports = {
	navKnowledge: "Bases de conhecimento",
	toastKnowledgeBase: "Base de conhecimento",
	tabKnowledge: "Conhecimento",
	knowledge: {
		title: "Bases de conhecimento",
		description:
			"Uma biblioteca do espaço de trabalho compartilhada pelos agentes vinculados a ela. Envie os documentos aqui e depois escolha, nas configurações do agente, quais bases ele pode consultar — um agente lê apenas as bases às quais está vinculado.",
		newBase: "Nova base",
		disabled:
			"Esta instalação não tem um banco de dados de conhecimento configurado, então ainda não é possível armazenar nada.",
		loading: "Carregando as bases de conhecimento…",
		loadFailed: "Não foi possível carregar as bases de conhecimento.",
		empty: {
			title: "Ainda não há bases de conhecimento",
			description:
				"Crie uma base e envie os documentos com os quais os agentes devem responder.",
		},
		counts_one: "{{count}} documento · {{chunks}} trechos",
		counts_other: "{{count}} documentos · {{chunks}} trechos",
		chunking: "Trechos de {{size}} tokens, com {{overlap}} tokens de sobreposição.",
		chunkingNote:
			"Vale para os documentos enviados a partir de agora. Reprocesse um documento existente para aplicar as novas configurações a ele.",
		edit: "Editar base",
		delete: "Excluir base",
		deleteDialog: {
			title: "Excluir a base de conhecimento?",
			description_one:
				"“{{name}}” e seu {{count}} documento serão excluídos, e todos os agentes vinculados perderão o acesso. Isso não pode ser desfeito.",
			description_other:
				"“{{name}}” e seus {{count}} documentos serão excluídos, e todos os agentes vinculados perderão o acesso. Isso não pode ser desfeito.",
			cancel: "Cancelar",
			deleting: "Excluindo…",
			confirm: "Excluir base",
			error: "Não foi possível excluir a base de conhecimento.",
		},
		formDialog: {
			createTitle: "Nova base de conhecimento",
			createDescription:
				"Uma pasta para os documentos que os agentes consultam. A divisão em trechos vale para todos os documentos enviados a ela.",
			editTitle: "Editar a base de conhecimento",
			editDescription:
				"Renomeie a base, descreva o que ela contém ou mude como os novos documentos são divididos em trechos.",
			nameLabel: "Nome",
			namePlaceholder: "Manual de engenharia",
			descriptionLabel: "Descrição",
			descriptionPlaceholder:
				"O que esta base cobre e para quais tarefas um agente deve usá-la?",
			chunkSizeLabel: "Tamanho do trecho",
			chunkSizeHint: "Tokens por trecho, {{min}}–{{max}}.",
			chunkOverlapLabel: "Sobreposição dos trechos",
			chunkOverlapHint:
				"Tokens compartilhados por trechos vizinhos; menor que o tamanho do trecho.",
			cancel: "Cancelar",
			save: "Salvar",
			saving: "Salvando…",
			create: "Criar base",
			nameTaken: "Já existe uma base de conhecimento com este nome.",
			invalidName: "O nome é obrigatório, com até 200 caracteres.",
			invalidChunking:
				"O tamanho do trecho deve ficar entre {{min}} e {{max}} tokens e a sobreposição deve ser menor.",
			notFound: "Esta base de conhecimento não existe mais.",
			generic: "Não foi possível salvar a base de conhecimento.",
		},
		documents: {
			title: "Documentos",
			description:
				"PDF, Word (.docx), HTML, Markdown, texto simples, CSV ou JSON — até 20 MB cada.",
			upload: "Enviar documentos",
			uploading: "Enviando…",
			dropHint: "Arraste os arquivos aqui ou selecione-os",
			duplicate:
				"“{{name}}” já está nesta base — nada foi enviado duas vezes.",
			uploadFailed: "Não foi possível enviar “{{name}}”: {{reason}}",
			uploadFailedGeneric: "o envio falhou.",
			uploadTooLarge: "o arquivo tem mais de 20 MB.",
			uploadUnsupported: "este tipo de arquivo não pode ser lido.",
			uploadEmpty: "o arquivo não tem texto para indexar.",
			loading: "Carregando os documentos…",
			loadFailed: "Não foi possível carregar os documentos.",
			empty: {
				title: "Ainda não há documentos",
				description:
					"Envie um arquivo e ele ficará disponível para busca em alguns segundos.",
			},
			columns: {
				name: "Documento",
				status: "Status",
				chunks: "Trechos",
				actions: "Ações",
			},
			status: {
				pending: "Na fila",
				processing: "Processando",
				ready: "Pronto",
				failed: "Falhou",
			},
			reprocess: "Reprocessar",
			reprocessError:
				"Não foi possível colocar o documento na fila para reprocessamento.",
			delete: "Excluir documento",
			deleteDialog: {
				title: "Excluir o documento?",
				description_one:
					"“{{name}}” e seu {{count}} trecho serão removidos desta base.",
				description_other:
					"“{{name}}” e seus {{count}} trechos serão removidos desta base.",
				cancel: "Cancelar",
				deleting: "Excluindo…",
				confirm: "Excluir",
				error: "Não foi possível excluir o documento.",
			},
		},
	},
	agentKnowledge: {
		title: "Conhecimento e dados",
		description:
			"Bases de conhecimento que este agente pode consultar. Uma base guarda documentos enviados que a Paca divide em trechos e reencontra pelo significado.",
		manage: "Gerenciar as bases de conhecimento",
		loading: "Carregando as bases de conhecimento…",
		loadFailed:
			"Não foi possível carregar as bases de conhecimento. Tente novamente.",
		empty: {
			title: "Ainda não há bases de conhecimento",
			description:
				"Um administrador do espaço de trabalho envia documentos em Configurações → Bases de conhecimento. Quando existir uma base, você poderá vinculá-la aqui.",
		},
		counts_one: "{{count}} documento · {{chunks}} trechos",
		counts_other: "{{count}} documentos · {{chunks}} trechos",
		bindingNote:
			"Um agente busca apenas nas bases às quais está vinculado. No modo automático a Paca adiciona ao prompt os trechos mais relevantes; o agente também pode buscá-los com sua ferramenta rag_search.",
		saveFailed: "Não foi possível salvar o vínculo. Tente novamente.",
	},
	threadSources: {
		title_one: "Fonte ({{count}})",
		title_other: "Fontes ({{count}})",
		citation: "Fonte {{index}}",
		preview: "Prévia de {{name}}",
		previewDescription: "{{kb}} · trecho {{chunk}}",
		score: "Relevância {{percent}}%",
		openOriginal: "Abrir original",
		close: "Fechar",
	},
};
