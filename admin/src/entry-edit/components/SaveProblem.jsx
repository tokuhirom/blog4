function describe(problem) {
    switch (problem.type) {
        case 'login':
            return (
                <>
                    ログインの有効期限が切れたため、保存できていません。このページを開いたまま
                    <a href="/admin/login" target="_blank">別のタブでログイン</a>
                    すると、自動で保存します。
                </>
            );
        case 'rejected':
            return `保存できていません。${problem.message}`;
        case 'stopped':
            return `${problem.message} このページからは保存できません。書いた内容をコピーしてから、リロードしてください。`;
        default:
            return '保存できていません。自動で再試行しています。';
    }
}

export function SaveProblem({ problem }) {
    if (!problem) return null;

    return (
        <div class="save-problem" role="alert">
            {describe(problem)}
        </div>
    );
}
