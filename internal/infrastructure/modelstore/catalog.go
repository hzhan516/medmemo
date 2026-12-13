package modelstore

// DefaultBaseURL 是模型默认下载源。
const DefaultBaseURL = "https://huggingface.co"

const (
	bgeRevision    = "/Xenova/bge-small-zh-v1.5/resolve/75c43b069aac4d136ba6bc1122f995fedcfd2781/"
	mmarcoRevision = "/cross-encoder/mmarco-mMiniLMv2-L12-H384-v1/resolve/1427fd652930e4ba29e8149678df786c240d8825/"
)

// Embedding 返回中文语义向量模型（MIT）。
func Embedding(name string) Model {
	return Model{Name: name, Files: []File{
		{Name: "model.onnx", Path: bgeRevision + "onnx/model_quantized.onnx", Size: 24010842, SHA256: "15b717c382bcb518ba457b93ea6850ede7f4f1cd8937454aa06972366cd19bcc"},
		{Name: "tokenizer.json", Path: bgeRevision + "tokenizer.json", Size: 439125, SHA256: "48cea5d44424912a6fd1ea647bf4fe50b55ab8b1e5879c3275f80e339e8fae26"},
		{Name: "config.json", Path: bgeRevision + "config.json", Size: 716, SHA256: "d4193ead3a810fd694fa8a31d7fc72fbaebc0668b603e398734bf2f6538ff42f"},
	}}
}

// Reranker 返回多语言重排序模型（Apache-2.0）。
func Reranker() Model {
	return Model{Name: "mmarco-mMiniLMv2-L12-H384-v1", Files: []File{
		{Name: "model.onnx", Path: mmarcoRevision + "onnx/model_quint8_avx2.onnx", Size: 118620016, SHA256: "6c2513767fb63d008a4377bef7a7a3555433d9436342bb53e35a3a72ffc52d4b"},
		{Name: "tokenizer.json", Path: mmarcoRevision + "tokenizer.json", Size: 17082660, SHA256: "62c24cdc13d4c9952d63718d6c9fa4c287974249e16b7ade6d5a85e7bbb75626"},
		{Name: "config.json", Path: mmarcoRevision + "config.json", Size: 891, SHA256: "cc2cfe51aa3fd759d21d21acf5dfd6994aa67a3c9210636d22e143699d336c77"},
	}}
}
