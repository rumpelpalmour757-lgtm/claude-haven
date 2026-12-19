using System.Text;

namespace Cage.Windows;

// The dialog owns an immutable snapshot. A multi-writer acknowledgement is
// valid only for this exact set of recipients, never for a subsequent edit.
internal sealed class AccountProjectPlan
{
    private readonly HashSet<AccountEnvironment> candidates;
    private AccountEnvironment[] reviewed = [];

    internal AccountProjectPlan(AccountEnvironment[] available)
    {
        var ids = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        var names = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        foreach (var item in available)
        {
            if (!ids.Add(item.Id) || !names.Add(item.Name.Normalize(NormalizationForm.FormKC)))
                throw new InvalidDataException("有两个窗口的环境名称或编号相同。请先核对并区分它们。");
        }
        candidates = [.. available];
    }

    internal void Acknowledge(AccountEnvironment[] selection) => reviewed = [.. selection];

    internal bool Allows(AccountEnvironment[] selection, bool tile)
    {
        if (selection.Length == 0 || selection.Distinct().Count() != selection.Length ||
            !selection.All(candidates.Contains)) return false;
        if (tile) return selection.Length == 2;
        return selection.Length == 1 || selection.SequenceEqual(reviewed);
    }
}
