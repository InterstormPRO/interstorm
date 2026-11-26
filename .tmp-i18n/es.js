// Spanish translations for the knowledge-base / RAG UI added in phase 4.5.
module.exports = {
	navKnowledge: "Bases de conocimiento",
	toastKnowledgeBase: "Base de conocimiento",
	tabKnowledge: "Conocimiento",
	knowledge: {
		title: "Bases de conocimiento",
		description:
			"Una biblioteca del espacio de trabajo compartida por los agentes vinculados a ella. Sube aquí los documentos y elige después en los ajustes de cada agente qué bases puede consultar: un agente solo lee las bases a las que está vinculado.",
		newBase: "Nueva base",
		disabled:
			"Esta instalación no tiene configurada ninguna base de datos de conocimiento, así que todavía no se puede guardar nada.",
		loading: "Cargando las bases de conocimiento…",
		loadFailed: "No se pudieron cargar las bases de conocimiento.",
		empty: {
			title: "Aún no hay bases de conocimiento",
			description:
				"Crea una base y sube los documentos con los que deben responder los agentes.",
		},
		counts_one: "{{count}} documento · {{chunks}} fragmentos",
		counts_other: "{{count}} documentos · {{chunks}} fragmentos",
		chunking:
			"Fragmentos de {{size}} tokens, con {{overlap}} tokens de solapamiento.",
		chunkingNote:
			"Se aplica a los documentos que se suban a partir de ahora. Vuelve a procesar un documento existente para aplicarle los nuevos ajustes.",
		edit: "Editar base",
		delete: "Eliminar base",
		deleteDialog: {
			title: "¿Eliminar la base de conocimiento?",
			description_one:
				"Se eliminará «{{name}}» junto con su {{count}} documento, y todos los agentes vinculados perderán el acceso. Esto no se puede deshacer.",
			description_other:
				"Se eliminará «{{name}}» junto con sus {{count}} documentos, y todos los agentes vinculados perderán el acceso. Esto no se puede deshacer.",
			cancel: "Cancelar",
			deleting: "Eliminando…",
			confirm: "Eliminar base",
			error: "No se pudo eliminar la base de conocimiento.",
		},
		formDialog: {
			createTitle: "Nueva base de conocimiento",
			createDescription:
				"Una carpeta para los documentos que buscan los agentes. Su configuración de fragmentos se aplica a todos los documentos que se suban a ella.",
			editTitle: "Editar la base de conocimiento",
			editDescription:
				"Cambia el nombre de la base, describe su contenido o modifica cómo se dividen en fragmentos los documentos nuevos.",
			nameLabel: "Nombre",
			namePlaceholder: "Manual de ingeniería",
			descriptionLabel: "Descripción",
			descriptionPlaceholder:
				"¿Qué cubre esta base y para qué tareas debería usarla un agente?",
			chunkSizeLabel: "Tamaño del fragmento",
			chunkSizeHint: "Tokens por fragmento, {{min}}–{{max}}.",
			chunkOverlapLabel: "Solapamiento de fragmentos",
			chunkOverlapHint:
				"Tokens compartidos por fragmentos contiguos; menor que el tamaño del fragmento.",
			cancel: "Cancelar",
			save: "Guardar",
			saving: "Guardando…",
			create: "Crear base",
			nameTaken: "Ya existe una base de conocimiento con este nombre.",
			invalidName: "El nombre es obligatorio, hasta 200 caracteres.",
			invalidChunking:
				"El tamaño del fragmento debe estar entre {{min}} y {{max}} tokens y el solapamiento debe ser menor.",
			notFound: "Esta base de conocimiento ya no existe.",
			generic: "No se pudo guardar la base de conocimiento.",
		},
		documents: {
			title: "Documentos",
			description:
				"PDF, Word (.docx), HTML, Markdown, texto plano, CSV o JSON — hasta 20 MB cada uno.",
			upload: "Subir documentos",
			uploading: "Subiendo…",
			dropHint: "Arrastra los archivos aquí o selecciónalos",
			duplicate:
				"«{{name}}» ya está en esta base: no se ha subido nada dos veces.",
			uploadFailed: "No se pudo subir «{{name}}»: {{reason}}",
			uploadFailedGeneric: "la subida falló.",
			uploadTooLarge: "el archivo supera los 20 MB.",
			uploadUnsupported: "no se puede leer este tipo de archivo.",
			uploadEmpty: "el archivo no tiene texto que indexar.",
			loading: "Cargando los documentos…",
			loadFailed: "No se pudieron cargar los documentos.",
			empty: {
				title: "Aún no hay documentos",
				description:
					"Sube un archivo y estará disponible para búsquedas en unos segundos.",
			},
			columns: {
				name: "Documento",
				status: "Estado",
				chunks: "Fragmentos",
				actions: "Acciones",
			},
			status: {
				pending: "En cola",
				processing: "Procesando",
				ready: "Listo",
				failed: "Falló",
			},
			reprocess: "Volver a procesar",
			reprocessError:
				"No se pudo poner el documento en cola para volver a procesarlo.",
			delete: "Eliminar documento",
			deleteDialog: {
				title: "¿Eliminar el documento?",
				description_one:
					"Se eliminará «{{name}}» junto con su {{count}} fragmento de esta base.",
				description_other:
					"Se eliminará «{{name}}» junto con sus {{count}} fragmentos de esta base.",
				cancel: "Cancelar",
				deleting: "Eliminando…",
				confirm: "Eliminar",
				error: "No se pudo eliminar el documento.",
			},
		},
	},
	agentKnowledge: {
		title: "Conocimiento y datos",
		description:
			"Bases de conocimiento que este agente puede consultar. Una base contiene documentos subidos que Paca divide en fragmentos y vuelve a encontrar por su significado.",
		manage: "Gestionar las bases de conocimiento",
		loading: "Cargando las bases de conocimiento…",
		loadFailed:
			"No se pudieron cargar las bases de conocimiento. Inténtalo de nuevo.",
		empty: {
			title: "Aún no hay bases de conocimiento",
			description:
				"Un administrador del espacio de trabajo sube documentos en Ajustes → Bases de conocimiento. Cuando exista una base, podrás vincularla aquí.",
		},
		counts_one: "{{count}} documento · {{chunks}} fragmentos",
		counts_other: "{{count}} documentos · {{chunks}} fragmentos",
		bindingNote:
			"Un agente solo busca en las bases a las que está vinculado. En modo automático Paca añade al prompt los fragmentos más relevantes; el agente también puede buscarlos por su cuenta con su herramienta rag_search.",
		saveFailed: "No se pudo guardar el vínculo. Inténtalo de nuevo.",
	},
	threadSources: {
		title_one: "Fuente ({{count}})",
		title_other: "Fuentes ({{count}})",
		citation: "Fuente {{index}}",
		preview: "Vista previa de {{name}}",
		previewDescription: "{{kb}} · fragmento {{chunk}}",
		score: "Relevancia {{percent}}%",
		openOriginal: "Abrir el original",
		close: "Cerrar",
	},
};
