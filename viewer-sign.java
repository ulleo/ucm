import java.io.File;
import java.security.KeyStore;
import java.security.PrivateKey;
import java.security.Signature;
import java.util.Base64;

// 在 APK 签名步骤中用同一证书签署清单。只从标准输入读签名原文，
// 只输出公开证书和签名，不导出密钥，也不将密码放入命令行。
class ViewerSign {
    public static void main(String[] args) throws Exception {
        var store = KeyStore.getInstance(new File(args[0]), System.getenv("UCM_VIEWER_STORE_PASSWORD").toCharArray());
        var alias = System.getenv("UCM_VIEWER_KEY_ALIAS");
        var key = (PrivateKey) store.getKey(alias, System.getenv("UCM_VIEWER_KEY_PASSWORD").toCharArray());
        var signer = Signature.getInstance(switch (key.getAlgorithm()) {
            case "RSA" -> "SHA256withRSA";
            case "EC" -> "SHA256withECDSA";
            default -> throw new IllegalArgumentException("不支持的 Viewer 签名类型");
        });
        signer.initSign(key);
        signer.update(System.in.readAllBytes());
        var base64 = Base64.getEncoder();
        System.out.println(base64.encodeToString(store.getCertificate(alias).getEncoded()));
        System.out.println(base64.encodeToString(signer.sign()));
    }
}
